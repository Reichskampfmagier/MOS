package main

import (
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"golang.org/x/sys/unix"
)

// Корзина по спецификации freedesktop.org (Trash 1.0) — та же, что у
// файловых менеджеров, gio trash и trash-cli:
//   - файл на том же диске, что и $XDG_DATA_HOME, → $XDG_DATA_HOME/Trash
//     (обычно ~/.local/share/Trash);
//   - на другом диске → <корень этого диска>/.Trash/<uid>, если общую
//     папку .Trash там завели (настоящая папка со sticky-битом), иначе
//     <корень>/.Trash-<uid>.
//
// Папка, открытая через ссылку («~/disk» → флешка), — это папка там, куда
// ссылка ведёт: и диск, и путь оригинала берутся настоящие.
//
// В корзине files/<имя> — сам файл, info/<имя>.trashinfo — откуда он
// (Path, закодированный как в URL) и когда удалён. Порядок такой, как
// велит спецификация: сначала занять имя, создав info-файл (O_EXCL —
// никто другой то же имя уже не займёт), потом перенести файл. Файл без
// сведений не остаётся: другие программы такого в корзине не видят.

// infoExt — окончание файла сведений.
const infoExt = ".trashinfo"

// maxName — предел длины имени файла в байтах (NAME_MAX: ext4, btrfs, xfs…).
// Имя в корзине вместе с infoExt должно в него влезать.
const maxName = 255

// TrashDir — папка корзины для файла по пути path (см. начало файла).
// Файла уже нет — по папке, где он был.
func TrashDir(path string) (string, error) {
	path = realEntry(path)
	if !exists(path) {
		path = filepath.Dir(path)
	}
	return trashOf(path)
}

// trashOf — корзина диска, на котором лежит path: настоящий путь, и он есть.
func trashOf(path string) (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	if _, err := os.Stat(home); err != nil {
		return "", err
	}
	var st unix.Stat_t
	if err := unix.Lstat(path, &st); err != nil {
		return "", &os.PathError{Op: "lstat", Path: path, Err: err}
	}
	data := dataHome(home)
	dev, err := devOf(data)
	if err != nil {
		return "", err
	}
	if st.Dev == dev {
		return filepath.Join(data, "Trash"), nil
	}
	root, err := fsRoot(path)
	if err != nil {
		return "", err
	}
	uid := strconv.Itoa(os.Getuid())
	if own := filepath.Join(root, ".Trash", uid); sharedTrash(own) {
		return own, nil
	}
	return filepath.Join(root, ".Trash-"+uid), nil
}

// sharedTrash — годится ли корзина own внутри общей папки .Trash в корне
// диска: общая — настоящая папка со sticky-битом (иначе спецификация велит
// ей не верить), own в ней уже своя или её можно создать.
func sharedTrash(own string) bool {
	shared := filepath.Dir(own)
	st, err := os.Lstat(shared)
	if err != nil || !st.IsDir() || st.Mode()&fs.ModeSticky == 0 {
		return false
	}
	if err := checkOwnDir(own); !errors.Is(err, fs.ErrNotExist) {
		return err == nil
	}
	return unix.Access(shared, unix.W_OK|unix.X_OK) == nil
}

// realEntry — тот же файл, но папка, где он лежит, — настоящим путём, без
// ссылок. Сам файл не разворачивается: в корзину уходит ссылка, а не то,
// куда она ведёт.
func realEntry(p string) string {
	return filepath.Join(realPath(filepath.Dir(p)), filepath.Base(p))
}

// dataHome — $XDG_DATA_HOME, если задан абсолютным путём (относительный
// спецификация XDG велит не замечать), иначе ~/.local/share.
func dataHome(home string) string {
	if d := os.Getenv("XDG_DATA_HOME"); filepath.IsAbs(d) {
		return filepath.Clean(d)
	}
	return filepath.Join(home, ".local", "share")
}

// devOf — устройство, на котором лежит (или ляжет, когда его создадут)
// путь p: ближайший существующий предок; ссылки — туда, куда ведут.
func devOf(p string) (uint64, error) {
	for {
		var st unix.Stat_t
		err := unix.Stat(p, &st)
		if err == nil {
			return st.Dev, nil
		}
		parent := filepath.Dir(p)
		if parent == p {
			return 0, err
		}
		p = parent
	}
}

// fsRoot — высший предок p на том же устройстве (корень ФС, его держит
// p). Самого p уже нет — начинаем с его папки.
func fsRoot(p string) (string, error) {
	var st unix.Stat_t
	if err := unix.Lstat(p, &st); err != nil {
		p = filepath.Dir(p)
		if err := unix.Stat(p, &st); err != nil {
			return "", err
		}
	}
	dir := p
	for {
		parent := filepath.Dir(dir)
		if parent == dir {
			return dir, nil
		}
		var pst unix.Stat_t
		if err := unix.Lstat(parent, &pst); err != nil {
			return "", err
		}
		if pst.Dev != st.Dev {
			return dir, nil
		}
		dir = parent
	}
}

// diskTrash — корень диска, если корзина лежит в нём (.Trash-<uid> или
// .Trash/<uid>); false — корзина в доме.
func diskTrash(tdir string) (root string, ok bool) {
	parent := filepath.Dir(tdir)
	switch {
	case strings.HasPrefix(filepath.Base(tdir), ".Trash-"):
		return parent, true
	case filepath.Base(parent) == ".Trash":
		return filepath.Dir(parent), true
	}
	return "", false
}

// checkOwnDir — p — настоящая папка (не ссылка) этого пользователя.
// Корень другого диска бывает открыт на запись всем: там чужой человек
// мог заранее подложить .Trash-<uid> или ссылку вместо неё.
func checkOwnDir(p string) error {
	var st unix.Stat_t
	if err := unix.Lstat(p, &st); err != nil {
		return err
	}
	if st.Mode&unix.S_IFMT != unix.S_IFDIR {
		return fmt.Errorf("not a directory: %s", p)
	}
	if st.Uid != uint32(os.Getuid()) {
		return fmt.Errorf("owned by another user: %s", p)
	}
	return nil
}

// prepareTrash — папки корзины есть (создаются с правами 0700); в корне
// другого диска все три — свои настоящие папки.
func prepareTrash(tdir string) error {
	dirs := []string{tdir, filepath.Join(tdir, "files"), filepath.Join(tdir, "info")}
	if _, ok := diskTrash(tdir); !ok {
		for _, d := range dirs {
			if err := os.MkdirAll(d, 0o700); err != nil {
				return err
			}
		}
		return nil
	}
	for _, d := range dirs {
		if err := os.Mkdir(d, 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
			return err
		}
		if err := checkOwnDir(d); err != nil {
			return err
		}
	}
	return nil
}

// checkTrash — корзине можно верить: на другом диске она и обе её папки —
// свои. Чего-то из них ещё нет — тоже годится: там пусто.
func checkTrash(tdir string) error {
	if _, ok := diskTrash(tdir); !ok {
		return nil
	}
	for _, d := range []string{tdir, filepath.Join(tdir, "files"), filepath.Join(tdir, "info")} {
		if err := checkOwnDir(d); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	return nil
}

// checkPlace — вещь из корзины на другом диске возвращается на тот же
// диск: ссылка на пути к orig могла бы увести её, например, в настройки
// этого компьютера, а корзину могли собрать на чужом.
func checkPlace(tdir, orig string) error {
	root, ok := diskTrash(tdir)
	if ok && !within(realPath(nearest(filepath.Dir(orig))), realPath(root)) {
		return fmt.Errorf("its place is on another disk: %s", filepath.Base(orig))
	}
	return nil
}

// infoPath — файл сведений о вещи name.
func infoPath(tdir, name string) string { return filepath.Join(tdir, "info", name+infoExt) }

// trashed — вещь, которую мы убрали в корзину: где она там лежит, откуда
// и какой она была. По info видно, что под этим именем в корзине всё ещё
// она, а не чужой файл с тем же именем.
type trashed struct {
	dir, name string // корзина и имя в ней
	orig      string // откуда
	info      fs.FileInfo
}

// check — наша вещь всё ещё в корзине.
func (t trashed) check() error {
	st, err := os.Lstat(filepath.Join(t.dir, "files", t.name))
	if err != nil {
		return fmt.Errorf("not in trash: %s", filepath.Base(t.orig))
	}
	orig, err := TrashInfo(t.dir, t.name)
	if err != nil {
		return err
	}
	if orig != t.orig || !os.SameFile(st, t.info) {
		return fmt.Errorf("another file has its name in trash: %s", filepath.Base(t.orig))
	}
	return nil
}

// restore — вернуть нашу вещь на место (чужую — отказ).
func (t trashed) restore() error {
	if err := t.check(); err != nil {
		return err
	}
	return RestoreFromTrash(t.dir, t.name)
}

// trashOne — один путь в корзину.
func trashOne(path string) (trashed, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return trashed{}, err
	}
	abs = realEntry(abs)
	st, err := os.Lstat(abs)
	if err != nil {
		return trashed{}, err
	}
	// Смонтированный диск в корзину не переносится: rename его не возьмёт,
	// а запасной путь «копия + удаление» стёр бы сам диск.
	if hasMount(abs) {
		return trashed{}, fmt.Errorf("%w: %s", errMount, filepath.Base(abs))
	}
	tdir, err := TrashDir(abs)
	if err != nil {
		return trashed{}, err
	}
	if within(tdir, abs) { // папка, в которой лежит сама корзина
		return trashed{}, fmt.Errorf("%w: %s", errTrashInside, filepath.Base(abs))
	}
	if err := prepareTrash(tdir); err != nil {
		return trashed{}, err
	}
	// В корзине на другом диске путь записывается от корня этого диска:
	// диск могут смонтировать в другое место, а запись останется верной.
	recorded := abs
	if root, ok := diskTrash(tdir); ok {
		if recorded, err = filepath.Rel(root, abs); err != nil {
			return trashed{}, err
		}
	}
	files, info := filepath.Join(tdir, "files"), filepath.Join(tdir, "info")
	name, f, err := reserveName(files, info, filepath.Base(abs))
	if err != nil {
		return trashed{}, err
	}
	infoFile := f.Name()
	_, werr := fmt.Fprintf(f, "[Trash Info]\nPath=%s\nDeletionDate=%s\n",
		escapeTrashPath(recorded), time.Now().Format("2006-01-02T15:04:05"))
	if err := errors.Join(werr, f.Close()); err != nil {
		os.Remove(infoFile)
		return trashed{}, err
	}
	dst := filepath.Join(files, name)
	if err := Move(abs, dst, nil); err != nil {
		// Файл остался на месте — сведения о нём не нужны. Если же в корзину
		// лёг (а оригинал удалился не весь), сведения остаются: так он виден
		// в корзине, а не лежит там тайком.
		if !exists(dst) {
			os.Remove(infoFile)
		}
		return trashed{}, err
	}
	if now, err := os.Lstat(dst); err == nil {
		st = now // корзина бывает и копией: на ней другой номер файла
	}
	return trashed{dir: tdir, name: name, orig: abs, info: st}, nil
}

// errTrashInside — в корзину убирают папку, внутри которой она сама.
var errTrashInside = errors.New("the trash itself is inside")

// reserveName — свободное имя в корзине: файла files/<имя> нет, а
// info/<имя>.trashinfo создан этим вызовом (открыт на запись). Длинное
// имя укорачивается так, чтобы с infoExt влезло в maxName; при совпадении
// — номер перед расширением, как у UniqueName.
func reserveName(files, info, base string) (string, *os.File, error) {
	limit := maxName - len(infoExt)
	for i := 0; i < 100000; i++ {
		name := fitNumbered(base, i, false, limit)
		if exists(filepath.Join(files, name)) {
			continue
		}
		f, err := os.OpenFile(filepath.Join(info, name+infoExt), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if errors.Is(err, fs.ErrExist) {
			continue
		}
		if err != nil {
			return "", nil, err
		}
		return name, f, nil
	}
	return "", nil, errors.New("trash: no free name")
}

// cutName — имя не длиннее limit байт: обрезается основа по границе знака
// UTF-8, расширение сохраняется, если оно короткое.
func cutName(name string, limit int) string {
	if len(name) <= limit {
		return name
	}
	base, ext := splitExt(name, false)
	if len(ext) > limit/2 {
		base, ext = name, ""
	}
	i := limit - len(ext)
	for i > 0 && !utf8.RuneStart(base[i]) {
		i--
	}
	return base[:i] + ext
}

// escapeTrashPath — путь для строки Path= : всё, кроме латинских букв,
// цифр, «-._~» и «/», — как %XX (так же кодируют gio и trash-cli). Иначе
// перевод строки в имени сломал бы файл, а «%» прочитался бы не так.
func escapeTrashPath(p string) string {
	var b strings.Builder
	for i := 0; i < len(p); i++ {
		c := p[i]
		if 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z' || '0' <= c && c <= '9' || strings.IndexByte("-._~/", c) >= 0 {
			b.WriteByte(c)
			continue
		}
		fmt.Fprintf(&b, "%%%02X", c)
	}
	return b.String()
}

// RestoreFromTrash — вернуть из корзины файл или папку на исходное место.
// Там что-то уже есть — отказ: поверх ничего не пишется.
func RestoreFromTrash(trashDir, name string) error {
	if err := checkTrash(trashDir); err != nil {
		return err
	}
	orig, err := TrashInfo(trashDir, name)
	if err != nil {
		return err
	}
	if err := checkPlace(trashDir, orig); err != nil {
		return err
	}
	src := filepath.Join(trashDir, "files", name)
	if _, err := os.Lstat(src); err != nil {
		return err
	}
	if exists(orig) {
		return fmt.Errorf("%w: %s", fs.ErrExist, filepath.Base(orig))
	}
	if err := os.MkdirAll(filepath.Dir(orig), 0o700); err != nil {
		return err
	}
	if err := Move(src, orig, nil); err != nil {
		return err
	}
	os.Remove(infoPath(trashDir, name))
	return nil
}

// TrashInfo — абсолютный путь оригинала для файла в корзине (readInfo).
func TrashInfo(trashDir, name string) (string, error) {
	orig, _, err := readInfo(trashDir, name)
	return orig, err
}

// readInfo — сведения о файле в корзине: путь оригинала и когда удалён
// (DeletionDate; нет её — нуль, это не ошибка).
func readInfo(trashDir, name string) (orig string, when time.Time, err error) {
	data, err := os.ReadFile(infoPath(trashDir, name))
	if err != nil {
		return "", time.Time{}, err
	}
	fields := map[string]string{}
	group := false
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimRight(line, "\r")
		if strings.HasPrefix(line, "[") {
			group = line == "[Trash Info]"
			continue
		}
		if k, v, ok := strings.Cut(line, "="); ok && group {
			if _, seen := fields[k]; !seen { // повторов быть не должно; верим первому
				fields[k] = v
			}
		}
	}
	when = parseDeleted(fields["DeletionDate"])
	path, ok := fields["Path"]
	if !ok {
		return "", when, errors.New("no Path= in trashinfo")
	}
	orig, err = infoOrig(trashDir, name, path)
	return orig, when, err
}

// infoOrig — путь оригинала из строки Path= (path — как записано),
// раскодированный. Относительный путь — от корня диска
// (diskTrash; у домашней корзины — от папки, где она лежит), выйти выше
// него нельзя. Корзина на диске не вернёт файл за пределы этого диска: её
// могли собрать на чужом компьютере.
func infoOrig(trashDir, name, path string) (string, error) {
	p, err := url.PathUnescape(path)
	if err != nil || p == "" {
		return "", fmt.Errorf("bad Path in trashinfo: %s", name)
	}
	root, disk := diskTrash(trashDir)
	if !disk {
		root = filepath.Dir(trashDir)
	}
	if filepath.IsAbs(p) {
		p = filepath.Clean(p)
		if disk && !within(p, root) {
			return "", fmt.Errorf("its place is on another disk: %s", name)
		}
		return p, nil
	}
	rel := filepath.Clean(p)
	if rel == ".." || strings.HasPrefix(rel, "../") {
		return "", fmt.Errorf("bad Path in trashinfo: %s", name)
	}
	return filepath.Join(root, rel), nil
}
