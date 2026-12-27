package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// Архив — место внутри базы для убранных файлов: .lagezentrum/archive, под теми же
// путями, что были в базе. Лежат бессрочно, пока их не вернут или не удалят насовсем.
// Папка служебная, поэтому граф, таблицы и ссылки её не видят. Когда и откуда убран
// файл — в archive.json; записи нет — прежнее место то же, что и место в архиве.
//
// Папка, которая в архиве (или при возврате в базе) уже есть, сливается с ней по
// файлу; занятое имя ничего не перезаписывает — второй получает номер. Слои идут за
// своим файлом, с тем же номером.

const (
	// ArchiveDir — архив, от корня базы.
	ArchiveDir = MarkerDir + "/archive"
	// ArchiveFile — когда и откуда убраны файлы.
	ArchiveFile = MarkerDir + "/archive.json"
)

var errReadOnly = errors.New("archive is read only")

// inArchive — путь (от корня базы) внутри архива.
func inArchive(p string) bool { return strings.HasPrefix(p, ArchiveDir+"/") }

// shelved — откуда файл (путь от корня базы) и когда убран.
type shelved struct {
	From string    `json:"from"`
	At   time.Time `json:"at"`
}

// archiveData — путь в архиве (от корня базы) → сведения. У того, что лежит внутри
// убранной папки, своих нет: они у папки.
type archiveData map[string]shelved

func loadArchive(base string) archiveData {
	a := archiveData{}
	if data, err := os.ReadFile(filepath.Join(base, ArchiveFile)); err != nil || json.Unmarshal(data, &a) != nil || a == nil {
		return archiveData{}
	}
	return a
}

// save — записать; то, чего в архиве уже нет, забывается.
func (a archiveData) save(base string) error {
	for p := range a {
		if _, err := os.Lstat(filepath.Join(base, p)); errors.Is(err, os.ErrNotExist) || !inArchive(p) {
			delete(a, p)
		}
	}
	data, err := json.Marshal(a)
	if err != nil {
		return err
	}
	return writeFileMode(filepath.Join(base, ArchiveFile), data, 0o600)
}

// of — откуда p из архива и когда убран: своё или ближайшей папки. ok — известно,
// когда.
func (a archiveData) of(p string) (s shelved, ok bool) {
	for d := p; inArchive(d); d = parentOf(d) {
		if s, ok := a[d]; ok && clean(s.From) && !under(s.From, MarkerDir) {
			return shelved{s.From + p[len(d):], s.At}, true
		}
	}
	return shelved{From: strings.TrimPrefix(p, ArchiveDir+"/")}, false
}

// inside — внутри папки p есть файлы со своими сведениями.
func (a archiveData) inside(p string) bool {
	for q := range a {
		if q != p && under(q, p) {
			return true
		}
	}
	return false
}

// archivePath — полный путь p из архива; не из архива или ссылкой наружу — отказ.
func archivePath(base, p string) (string, error) {
	if !clean(p) || !inArchive(p) {
		return "", fmt.Errorf("%s: %w", p, errOutside)
	}
	return checkInside(base, filepath.Join(base, p))
}

// placeOf — полный путь p, где бы он ни был: в архиве или в базе; dirs — создать папки,
// где он лежит.
func placeOf(base, p string, dirs bool) (string, error) {
	if !inArchive(p) {
		if dirs {
			if err := mkdirIn(base, parentOf(p)); err != nil {
				return "", err
			}
		}
		return basePath(base, p)
	}
	if dirs {
		if _, err := checkInside(base, filepath.Join(base, ArchiveDir)); err != nil {
			return "", err
		}
		if err := os.MkdirAll(filepath.Join(base, parentOf(p)), 0o700); err != nil {
			return "", err
		}
	}
	return archivePath(base, p)
}

// carry — переименовать from в to, между базой и архивом в любую сторону, ровно туда.
// made — самая верхняя папка базы, которую для этого пришлось создать.
func carry(base, from, to string) (made string, err error) {
	src, err := placeOf(base, from, false)
	if errors.Is(err, fs.ErrNotExist) {
		return "", fmt.Errorf("%s: %w", filepath.Base(from), errGone)
	}
	if err != nil {
		return "", err
	}
	if _, err := os.Lstat(src); err != nil {
		return "", fmt.Errorf("%s: %w", filepath.Base(from), errGone)
	}
	if !inArchive(to) {
		if back := findPass(src); back != "" { // вернулась бы вторая база паролей
			if have := findPass(base + "/"); have != "" {
				return "", onePass(have)
			}
		}
		for d := parentOf(to); d != "" && !realDir(base, d); d = parentOf(d) {
			made = d
		}
	}
	dst, err := placeOf(base, to, true)
	if err == nil {
		err = moveNoReplace(src, dst)
	}
	if err != nil {
		pruneMade(base, to, made)
		return "", err
	}
	pruneMade(base, from, "")
	return made, nil
}

// pruneMade — папки, опустевшие без p: в архиве — все, в базе — до made, созданной
// для него, и папка слоёв. Не пустые остаются.
func pruneMade(base, p, made string) {
	pruneArchive(base, p)
	if inArchive(p) {
		return
	}
	if pruneLayers(base, []string{p}); made == "" { // layers.go
		return
	}
	for d := parentOf(p); under(d, made); d = parentOf(d) {
		if full, err := basePath(base, d); err != nil || os.Remove(full) != nil {
			return
		}
	}
}

// pruneArchive — папки архива, опустевшие без p, удаляются сами.
func pruneArchive(base, p string) {
	if !inArchive(p) {
		return
	}
	for d := parentOf(p); inArchive(d); d = parentOf(d) {
		if full, err := archivePath(base, d); err != nil || os.Remove(full) != nil {
			return // не пустая
		}
	}
}

// vacant — свободное имя для p: занято — с номером. Имя с номером не берёт себе чужие
// слои: их место тоже должно быть свободно.
func vacant(base, p string, dir bool) string {
	taken := func(p string) bool {
		_, err := os.Lstat(filepath.Join(base, p))
		return err == nil
	}
	if !taken(p) {
		return p
	}
	for i := 1; ; i++ {
		q := filepath.Join(parentOf(p), cutName(numbered(filepath.Base(p), i, dir), maxName-len(LayersExt)))
		if !taken(q) && (dir || !layerName(q) || !taken(q+LayersExt)) {
			return q
		}
	}
}

func realDir(base, p string) bool {
	st, err := os.Lstat(filepath.Join(base, p))
	return err == nil && st.IsDir()
}

// mover — одно действие: шаги, которые уже сделаны.
type mover struct {
	base  string
	meta  archiveData
	steps []step
}

// one — перенести p целиком в свободное место у to.
func (v *mover) one(p, to string) error {
	s := step{Op: opArchive, From: p, To: vacant(v.base, to, realDir(v.base, p)), At: time.Now()}
	if inArchive(p) {
		was, _ := v.meta.of(p)
		s.Op, s.Home, s.At = opRestore, was.From, was.At
	}
	return v.do(s)
}

// do — выполнить шаг и записать.
func (v *mover) do(s step) error {
	made, err := carry(v.base, s.From, s.To)
	if err != nil {
		return err
	}
	if s.Op == opRestore {
		s.Made = made
	}
	v.note(s)
	v.steps = append(v.steps, s)
	return nil
}

// note — сведения об архиве после шага s.
func (v *mover) note(s step) {
	if s.Op == opArchive {
		v.meta[s.To] = shelved{s.From, s.At}
		return
	}
	for p := range v.meta {
		if under(p, s.From) {
			delete(v.meta, p)
		}
	}
}

// back — отменить шаг: ровно на прежнее место; папки, созданные для него, убираются.
func (v *mover) back(s step) error {
	if s.Op == opEmpty {
		return undoStep(v.base, s)
	}
	if _, err := carry(v.base, s.To, s.From); err != nil {
		return err
	}
	if s.Op == opArchive {
		v.note(step{Op: opRestore, From: s.To})
	} else {
		pruneMade(v.base, s.To, s.Made)
		v.meta[s.From] = shelved{s.Home, s.At}
	}
	return nil
}

// tree — перенести p и всё, что в нём, в to(p). Такая папка там уже есть или у файлов
// внутри свои прежние места — по одному.
func (v *mover) tree(p string, to func(p string) string) error {
	dst := to(p)
	if realDir(v.base, p) && (realDir(v.base, dst) || v.meta.inside(p)) {
		list, err := os.ReadDir(filepath.Join(v.base, p))
		if err != nil {
			return err
		}
		names := map[string]bool{}
		for _, e := range list {
			names[e.Name()] = !e.IsDir()
		}
		for _, e := range list {
			if of, ok := strings.CutSuffix(e.Name(), LayersExt); ok && e.IsDir() && names[of] && layerName(of) {
				continue // слои уходят со своим файлом
			}
			if err := v.tree(filepath.Join(p, e.Name()), to); err != nil {
				return err
			}
		}
		return v.emptied(p)
	}
	layers := !realDir(v.base, p) && hasLayers(v.base, p)
	if err := v.one(p, dst); err != nil {
		return err
	}
	if layers {
		at := v.steps[len(v.steps)-1].To // с тем же номером; часть слоёв там уже может быть
		return v.tree(p+LayersExt, func(q string) string { return at + q[len(p):] })
	}
	return nil
}

// emptied — папка p, из которой всё ушло по одному, удаляется; из базы — шагом, чтобы
// отмена вернула и её.
func (v *mover) emptied(p string) error {
	full, err := placeOf(v.base, p, false)
	if err != nil || !realDir(v.base, p) {
		return nil // опустела — и уже убрана
	}
	if list, err := os.ReadDir(full); err != nil || len(list) > 0 {
		return err
	}
	if err := os.Remove(full); err != nil {
		return err
	}
	if pruneArchive(v.base, p); !inArchive(p) {
		v.steps = append(v.steps, step{Op: opEmpty, From: p})
	}
	return nil
}

// run — всё действие с p: вышло или ничего не изменилось. Шаги с ошибкой — то, что
// вернуть назад не удалось: их ещё можно отменить.
func (v *mover) run(p string, to func(p string) string) ([]step, error) {
	if full, err := placeOf(v.base, p, false); err != nil {
		return nil, err
	} else if _, err := os.Lstat(full); err != nil {
		return nil, fmt.Errorf("%s: %w", filepath.Base(p), errGone)
	}
	err := v.tree(p, to)
	if err == nil {
		err = v.meta.save(v.base)
	}
	if err != nil {
		for _, s := range slices.Backward(v.steps) {
			if v.back(s) != nil {
				break
			}
			v.steps = v.steps[:len(v.steps)-1]
		}
		v.meta.save(v.base)
	}
	return v.steps, err
}

// archiveItem — убрать rel в архив вместе со слоями.
func archiveItem(base, rel string) ([]step, error) {
	if inArchive(rel) {
		return nil, fmt.Errorf("%s: %w", rel, errOutside)
	}
	v := mover{base: base, meta: loadArchive(base)}
	return v.run(rel, func(p string) string { return ArchiveDir + "/" + p })
}

// restoreArchived — вернуть p из архива туда, где он был.
func restoreArchived(base, p string) ([]step, error) {
	if !inArchive(p) {
		return nil, fmt.Errorf("%s: %w", p, errOutside)
	}
	v := mover{base: base, meta: loadArchive(base)}
	return v.run(p, func(p string) string { s, _ := v.meta.of(p); return s.From })
}

// archiveStep — выполнить шаг снова (undo — отменить): ровно туда, где он был.
func archiveStep(base string, s step, undo bool) error {
	v := mover{base: base, meta: loadArchive(base)}
	do, revert := v.do, v.back
	if undo {
		do, revert = v.back, v.do
	}
	if err := do(s); err != nil {
		return err
	}
	err := v.meta.save(base)
	if err != nil {
		revert(s) // шаг либо сделан и записан, либо его не было
	}
	return err
}

// deleteForever — удалить p из архива насовсем, со слоями. Ответ — что пропало.
func deleteForever(base, p string) ([]string, error) {
	full, err := archivePath(base, p)
	if err != nil {
		return nil, err
	}
	if _, err := os.Lstat(full); err != nil {
		return nil, fmt.Errorf("%s: %w", filepath.Base(p), errGone)
	}
	if err := journalLoosen(base); err != nil { // journal.go
		return nil, err
	}
	all := []string{p}
	if !realDir(base, p) && hasLayers(base, p) {
		all = append(all, p+LayersExt)
	}
	var gone []string
	for _, q := range all {
		if err = os.RemoveAll(filepath.Join(base, q)); err != nil { // ссылку — саму, не то, куда ведёт
			break
		}
		gone = append(gone, q)
	}
	pruneArchive(base, p)
	if serr := loadArchive(base).save(base); err == nil {
		err = serr
	}
	return gone, err
}
