package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"golang.org/x/sys/unix"

	"mos/internal/notify"
	"mos/internal/screenspy"
	"mos/internal/userbus"
)

// runRecord — запись монитора в файл: настройки из файла и gpu-screen-recorder
// через runRecorder (сигналы службы — ему, сбой кодировщика видеокарты —
// запись процессором). Файл называется по времени начала. Мало места —
// запись останавливается сама: иначе она заняла бы весь диск.
func runRecord(output string) error {
	if !screenspy.ValidOutput(output) {
		return fmt.Errorf("bad monitor name %q", output)
	}
	s, err := screenspy.Load()
	if err != nil {
		return err
	}
	dir := s.RecordDir()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	space := func() error { return lowSpace(dir) }
	if err := space(); err != nil {
		return err
	}
	bin, err := exec.LookPath(screenspy.Recorder)
	if err != nil {
		return err
	}
	file := screenspy.RecordFile(s, output, time.Now())
	audio := s.Record.Audio && recordAudio(output)
	err = runRecorder(bin, screenspy.RecordArgs(s, output, file, audio), space)
	fi, statErr := os.Stat(file)
	written := statErr == nil && fi.Size() > 0
	switch {
	case err != nil && written:
		return fmt.Errorf("%w · recorded so far: %s", err, screenspy.Short(file))
	case err != nil:
		return err
	case !written:
		return errors.New("nothing was recorded")
	}
	return keepRecorded(output, file)
}

// minFree — сколько места на диске запись всегда оставляет. Переменная — для
// тестов.
var minFree uint64 = 1_000_000_000

// lowSpace — на диске с папкой dir мало места. Не узнать — не мешает.
func lowSpace(dir string) error {
	var st unix.Statfs_t
	if unix.Statfs(dir, &st) == nil && st.Bavail*uint64(st.Bsize) < minFree {
		return fmt.Errorf("less than %s free on disk", human(int64(minFree)))
	}
	return nil
}

// recordAudio — у этого ли монитора звук записи: он первый по счёту из
// записываемых. Записи всех мониторов запускаются по счёту
// (recordStartAll), поэтому первый всегда видит себя первым, а остальные уже
// видят его. Не узнать — звук у него.
func recordAudio(output string) bool {
	st, err := readState()
	if err != nil {
		return true
	}
	on := recording(st)
	if !slices.Contains(on, output) {
		on = append(on, output)
	}
	return screenspy.AudioOutput(on) == output
}

// readState, systemctl — systemd; переменные — для тестов.
var readState = func() (screenspy.State, error) {
	conn, err := userbus.Connect()
	if err != nil {
		return screenspy.State{}, err
	}
	defer conn.Close()
	return screenspy.ReadState(conn)
}

var systemctl = func(args ...string) error {
	cmd := exec.Command("systemctl", append([]string{"--user"}, args...)...)
	if out, err := cmd.CombinedOutput(); err != nil {
		if s := oneLine(string(out)); s != "" {
			return errors.New(s)
		}
		return fmt.Errorf("systemctl %s: %w", args[0], err)
	}
	return nil
}

// recordToggle — идёт запись (на любом мониторе) — остановить её всю, нет —
// начать: all — на всех мониторах, иначе на мониторе с фокусом. Это клавиши
// sway; выбор монитора в окне действует только на запись из окна. Прошлая
// запись ещё дописывается — новая не начинается: второе нажатие значит, что
// человек не увидел остановки.
func recordToggle(all bool) error {
	st, err := readState()
	if err != nil {
		return err
	}
	if running := recording(st); len(running) > 0 {
		return recordStopAll(running)
	}
	if len(stopping(st)) > 0 {
		return nil // «recording saved» появится, когда допишется
	}
	outs, err := screenspy.Outputs()
	if err != nil {
		return err
	}
	choice := ""
	if all {
		choice = screenspy.AllOutputs
	}
	targets := recordTargets(choice, outs)
	if len(targets) == 0 {
		return fmt.Errorf("no monitor to record")
	}
	return recordStartAll(targets)
}

// recordTargets — какие мониторы записывать по выбору choice: все по
// счёту (AllOutputs), монитор с фокусом ("") или названный.
func recordTargets(choice string, outs []screenspy.Output) []string {
	if choice == screenspy.AllOutputs {
		var names []string
		for _, o := range outs {
			names = append(names, o.Name)
		}
		return names
	}
	o := choice
	if o == "" {
		o = screenspy.Focused(outs)
	}
	if o == "" {
		return nil
	}
	return []string{o}
}

// recording — мониторы, на которых сейчас идёт запись.
func recording(st screenspy.State) []string { return recordsIn(st, screenspy.Unit.Running) }

// stopping — мониторы, запись которых останавливается: файл дописывается.
func stopping(st screenspy.State) []string { return recordsIn(st, screenspy.Unit.Stopping) }

func recordsIn(st screenspy.State, is func(screenspy.Unit) bool) []string {
	var outs []string
	for out, u := range st.Record {
		if is(u) {
			outs = append(outs, out)
		}
	}
	slices.Sort(outs)
	return outs
}

// shownError — ошибка, о которой уже сообщили уведомлением: второе не нужно.
type shownError struct{ error }

func recordUnits(outs []string) ([]string, error) {
	units := make([]string, 0, len(outs))
	for _, o := range outs {
		if !screenspy.ValidOutput(o) {
			return nil, fmt.Errorf("bad monitor name %q", o)
		}
		units = append(units, screenspy.RecordUnit(o))
	}
	return units, nil
}

// recordStartAll — запустить записи по порядку (первый — со звуком).
// systemctl отвечает, когда рекордеры проработали readyAfter или упали,
// и тогда о сбое скажет сама служба (OnFailure=, failed). Об идущей записи
// говорит знак на экране; знак выключен — announce, до начала съёмки.
func recordStartAll(outs []string) error {
	units, err := recordUnits(outs)
	if err != nil {
		return err
	}
	ok, end := announce()
	if !ok {
		return nil // эту запись уже начинают: второе нажатие подряд
	}
	defer end()
	_ = systemctl(append([]string{"reset-failed"}, units...)...) // прошлый сбой уже не новость
	startErr := systemctl(append([]string{"start"}, units...)...)
	if startErr == nil {
		return nil
	}
	st, err := readState()
	if err != nil {
		return startErr
	}
	var failed []string
	var why string
	for _, o := range outs {
		if u := st.Record[o]; u.Failed() {
			failed, why = append(failed, o), u.Status
		}
	}
	switch {
	case len(failed) > 0:
		return shownError{errors.New(strings.TrimSuffix("recording failed on "+joinOutputs(failed)+": "+why, ": "))}
	case strings.Contains(startErr.Error(), "canceled"):
		return nil // остановили раньше, чем началась
	}
	return startErr
}

// recordStopAll — остановить записи. Остановка ждёт, пока файл дописан;
// «recording saved» покажет служба после неё (OnSuccess=, recorded).
func recordStopAll(outs []string) error {
	units, err := recordUnits(outs)
	if err != nil {
		return err
	}
	return systemctl(append([]string{"stop"}, units...)...)
}

func joinOutputs(outs []string) string { return strings.Join(outs, " · ") }

// failed — служба записи или повтора упала (OnFailure= у неё): уведомление с
// причиной. Окна может не быть, а человек уверен, что запись идёт.
func failed(unit string) error {
	// Остальные мониторы могли закончить раньше: о них сказать в любом случае.
	return errors.Join(tellFailure(unit), recorded())
}

func tellFailure(unit string) error {
	conn, err := userbus.Connect()
	if err != nil {
		return err
	}
	defer conn.Close()
	text, err := screenspy.Failure(conn, unit)
	if err != nil {
		return err
	}
	notify.Error("screenspy", text)
	return nil
}

// flashFor — сколько «recording…» видно перед съёмкой без знака.
const flashFor = time.Second

// announce — знак выключен: сказать о записи до её начала, чтобы сообщение
// не попало в видео. ok — можно начинать; false — это уже делает другой
// запуск. end — запись началась или не вышла.
func announce() (ok bool, end func()) {
	s, err := screenspy.Load()
	if err != nil || !s.Record.NoSign {
		return true, func() {}
	}
	lock, err := os.OpenFile(filepath.Join(os.Getenv("XDG_RUNTIME_DIR"), "mos-record.lock"), os.O_CREATE|os.O_RDWR|unix.O_CLOEXEC, 0o600)
	if err != nil {
		lock = nil // без замка: предупредить важнее
	} else if errors.Is(unix.Flock(int(lock.Fd()), unix.LOCK_EX|unix.LOCK_NB), unix.EWOULDBLOCK) {
		lock.Close()
		return false, nil
	}
	notify.Flash("screenspy", "recording…", flashFor)
	return true, func() { lock.Close() }
}

// recordedDir — готовые записи, о которых ещё не сказали: файл с именем
// монитора, в нём — путь записи.
func recordedDir() string { return filepath.Join(os.Getenv("XDG_RUNTIME_DIR"), "mos-recorded") }

// keepRecorded — запись монитора output дописана в file. Говорить рано: пока
// служба не кончилась, действует тишина.
func keepRecorded(output, file string) error {
	if err := os.MkdirAll(recordedDir(), 0o700); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(recordedDir(), output), []byte(file), 0o600)
}

// hushEnds — за сколько после конца записи herald снимает тишину.
// Переменная — для тестов.
var hushEnds = 500 * time.Millisecond

// recorded — запись монитора закончилась (OnSuccess= у службы). Говорит
// последняя из записей и обо всех сразу.
func recorded() error {
	st, err := readState()
	if err != nil {
		return err
	}
	if len(recording(st)) > 0 || len(stopping(st)) > 0 {
		return nil
	}
	// Закончиться одновременно могли две: папка достаётся одной.
	mine := fmt.Sprintf("%s.%d", recordedDir(), os.Getpid())
	if err := os.Rename(recordedDir(), mine); errors.Is(err, os.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	defer os.RemoveAll(mine)
	done, err := os.ReadDir(mine)
	if err != nil {
		return err
	}
	var files []string
	for _, f := range done {
		if b, err := os.ReadFile(filepath.Join(mine, f.Name())); err == nil {
			files = append(files, screenspy.Short(string(b)))
		}
	}
	time.Sleep(hushEnds)
	notify.Info("screenspy", "recording saved", strings.Join(files, " · "))
	return nil
}
