package main

import (
	"path/filepath"
	"slices"
	"sync"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"
)

// coalesce — события чаще этого склеиваются в одно: вставка 500 файлов
// даёт тысячи событий, а перечитать папку хватит нескольких раз.
const coalesce = 150 * time.Millisecond

// watchMask — что сообщает inotify о самой папке: появилось, пропало,
// переименовано, изменено, атрибуты; сама папка удалена или переименована.
const watchMask = unix.IN_CREATE | unix.IN_DELETE | unix.IN_MOVED_FROM | unix.IN_MOVED_TO |
	unix.IN_MODIFY | unix.IN_ATTRIB | unix.IN_DELETE_SELF | unix.IN_MOVE_SELF

// pathMask — что нужно знать о папках выше: не пропал ли, не появился ли
// снова путь к нашей.
const pathMask = unix.IN_CREATE | unix.IN_DELETE | unix.IN_MOVED_FROM | unix.IN_MOVED_TO

// goneMask — наблюдение кончилось: папку удалили или переименовали, диск
// отмонтировали.
const goneMask = unix.IN_DELETE_SELF | unix.IN_MOVE_SELF | unix.IN_UNMOUNT | unix.IN_IGNORED

// watcher — наблюдение за папкой и путём к ней. Горутина спит в ядре, пока
// ничего не происходит.
type watcher struct {
	ino    int                // inotify
	wake   int                // eventfd: Close будит горутину
	mounts int                // /proc/self/mountinfo: диск смонтировали или отмонтировали; −1 — нет
	self   int32              // наблюдение за самой папкой; −1 — её нет
	above  map[int32][]string // папка выше → имена в ней, через которые идёт путь к нашей

	mu   sync.Mutex
	dead bool // Close звали или горутина вышла: номера fd больше не наши
}

// newWatcher — следить за папкой dir и звать cb, когда в ней что-то
// изменилось; lost — изменился сам путь к ней (удалена, переименована она
// или папка выше, диск извлечён или вставлен): наблюдение пора ставить
// заново. Папки нет — следим, не появится ли. Сразу за первым событием —
// cb, дальше не чаще раза в coalesce: последнее событие пачки тоже
// дойдёт.
func newWatcher(dir string, cb func(lost bool)) (*watcher, error) {
	ino, err := unix.InotifyInit1(unix.IN_NONBLOCK | unix.IN_CLOEXEC)
	if err != nil {
		return nil, err
	}
	w := &watcher{ino: ino, wake: -1, mounts: -1, self: -1, above: map[int32][]string{}}
	wd, err := unix.InotifyAddWatch(ino, dir, watchMask|unix.IN_ONLYDIR)
	if err == nil {
		w.self = int32(wd)
	}
	for p := dir; filepath.Dir(p) != p; p = filepath.Dir(p) {
		// MASK_ADD: через ссылки папка выше может оказаться и самой нашей.
		if wd, err := unix.InotifyAddWatch(ino, filepath.Dir(p), pathMask|unix.IN_ONLYDIR|unix.IN_MASK_ADD); err == nil {
			w.above[int32(wd)] = append(w.above[int32(wd)], filepath.Base(p))
		}
	}
	if w.self < 0 && len(w.above) == 0 {
		unix.Close(ino)
		return nil, err
	}
	if w.wake, err = unix.Eventfd(0, unix.EFD_CLOEXEC|unix.EFD_NONBLOCK); err != nil {
		unix.Close(ino)
		return nil, err
	}
	if fd, err := unix.Open("/proc/self/mountinfo", unix.O_RDONLY|unix.O_CLOEXEC, 0); err == nil {
		w.mounts = fd
	}
	go w.loop(cb)
	return w, nil
}

// loop — читать события и звать cb, пока не Close. fd закрывает сама
// горутина, когда выходит: так их номера не достанутся новому наблюдению,
// пока эта горутина ещё может их читать.
func (w *watcher) loop(cb func(lost bool)) {
	defer func() {
		w.mu.Lock()
		defer w.mu.Unlock()
		w.dead = true
		for _, fd := range []int{w.ino, w.wake, w.mounts} {
			if fd >= 0 {
				unix.Close(fd)
			}
		}
	}()
	buf := make([]byte, 4096*8)
	var last time.Time     // когда звали cb
	var pending, lost bool // было событие, о котором cb ещё не знает
	fds := []unix.PollFd{{Fd: int32(w.ino), Events: unix.POLLIN}, {Fd: int32(w.wake), Events: unix.POLLIN}}
	if w.mounts >= 0 {
		// Ядро будит (POLLPRI), когда меняется список смонтированного.
		fds = append(fds, unix.PollFd{Fd: int32(w.mounts), Events: unix.POLLPRI})
	}
	for {
		wait := -1 // спать, пока ничего не происходит
		if pending {
			wait = int(max(coalesce-time.Since(last), 0)/time.Millisecond) + 1
		}
		if _, err := unix.Poll(fds, wait); err == unix.EINTR {
			continue
		} else if err != nil {
			return
		}
		if fds[1].Revents != 0 {
			return // Close
		}
		if w.mounts >= 0 && fds[2].Revents&unix.POLLPRI != 0 {
			pending, lost = true, true
		}
		for {
			n, err := unix.Read(w.ino, buf)
			if err == unix.EINTR {
				continue
			}
			if err == unix.EAGAIN || n <= 0 {
				break // событий пока нет
			}
			if err != nil {
				return
			}
			c, l := w.changed(buf[:n])
			pending, lost = pending || c, lost || l
		}
		if pending && time.Since(last) >= coalesce {
			l := lost
			pending, lost, last = false, false, time.Now()
			cb(l)
		}
	}
}

// changed — есть ли в буфере событий изменение папки (hit) и пути к ней
// (lost).
func (w *watcher) changed(buf []byte) (hit, lost bool) {
	for off := 0; off+unix.SizeofInotifyEvent <= len(buf); {
		hdr := (*unix.InotifyEvent)(unsafe.Pointer(unsafe.SliceData(buf[off:])))
		next := off + unix.SizeofInotifyEvent + int(hdr.Len)
		if next > len(buf) {
			break // обрезанное событие — разбор стоп
		}
		name := unix.ByteSliceToString(buf[off+unix.SizeofInotifyEvent : next])
		off = next
		if hdr.Mask&unix.IN_Q_OVERFLOW != 0 { // часть событий потеряна — любое могло быть
			return true, true
		}
		if hdr.Wd == w.self && hdr.Mask&(watchMask|goneMask) != 0 {
			hit = true
			lost = lost || hdr.Mask&goneMask != 0
		}
		if names, ok := w.above[hdr.Wd]; ok {
			if hdr.Mask&goneMask != 0 || (hdr.Mask&pathMask != 0 && slices.Contains(names, name)) {
				hit, lost = true, true
			}
		}
	}
	return hit, lost
}

// Close — остановить наблюдение (fd закроет горутина, см. loop).
// Идемпотентно.
func (w *watcher) Close() {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.dead {
		return
	}
	w.dead = true
	unix.Write(w.wake, []byte{1, 0, 0, 0, 0, 0, 0, 0})
}
