package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Буфер обмена и вставка: Ctrl+C, Ctrl+X, Ctrl+V, Alt+C.

// copyToBuffer — положить выделенное в буфер обмена Wayland. Без активного
// выделения копирование и вырезание не происходят: буфер не трогаем. Метка
// и фон строк — сразу, запись в буфер — в фоне.
func (m *model) copyToBuffer(cut bool) {
	paths := m.selPaths()
	if len(paths) == 0 {
		return
	}
	m.setBuf(paths, cut)
	m.putClip(func() error { return CopyBuffer(paths, cut) })
}

// copyTextChoice — меню Alt+C: n — имена, p — пути (по одному на
// строку) в обычный текстовый буфер. Файлов в буфере после этого нет.
func (m *model) copyTextChoice(choice string) {
	paths := m.targetPaths()
	if len(paths) == 0 {
		return
	}
	parts := make([]string, 0, len(paths))
	for _, p := range paths {
		if choice == "n" {
			parts = append(parts, filepath.Base(p))
		} else {
			parts = append(parts, p)
		}
	}
	m.setBuf(nil, false)
	m.putClip(func() error { return CopyTextBuffer(strings.Join(parts, "\n")) })
}

// putClip — записать в буфер в фоне, по порядку нажатий. Не вышло —
// причина словами, метка снята: в буфере не то, что она обещает.
func (m *model) putClip(put func() error) {
	gen := m.bufGen
	fail := func(m *model, err error) {
		if m.bufGen == gen {
			m.setBuf(nil, false)
		}
		m.report(say(err))
	}
	if m.send == nil {
		if err := put(); err != nil {
			fail(m, err)
		}
		return
	}
	send := m.send
	m.bg.clip.run(func() {
		clipMu.Lock()
		err := put()
		clipMu.Unlock()
		if err != nil {
			send(applyMsg(func(m *model) { fail(m, err) }))
		}
	})
}

// setBuf — что теперь в буфере: метка внизу и фон строк. Пока метка есть,
// за буфером следим: займёт его другая программа — метка уйдёт.
func (m *model) setBuf(paths []string, cut bool) {
	m.bufGen++
	m.bufList, m.bufCut = paths, cut && len(paths) > 0
	m.bufPaths = make(map[string]bool, len(paths))
	for _, p := range paths {
		m.bufPaths[filepath.Clean(p)] = true
	}
	if len(paths) == 0 || m.send == nil || m.bg.clip.watch != nil {
		return
	}
	send := m.send
	if stop, err := wlWatchFn(func() { send(clipChangedMsg{}) }); err == nil {
		m.bg.clip.watch = stop
	}
}

// clipChangedMsg — буфер обмена сменился (в том числе нами самими).
type clipChangedMsg struct{}

// checkBuf — в буфере всё ещё то, что обещает метка? Нет — метка уходит.
// Пока идёт операция, проверка ждёт её конца: вставка вырезанного меняет
// буфер сама.
func (m *model) checkBuf() {
	if len(m.bufList) == 0 || m.send == nil {
		return
	}
	if m.op != nil {
		m.clipDirty = true
		return
	}
	paths, cut, gen, send := m.bufList, m.bufCut, m.bufGen, m.send
	m.bg.clip.run(func() { // после наших собственных записей
		if bufferIs(paths, cut) {
			return
		}
		send(applyMsg(func(m *model) {
			if m.bufGen == gen {
				m.setBuf(nil, false)
			}
		}))
	})
}

// inBuf — строка e текущей папки лежит в буфере.
func (m model) inBuf(e entry) bool {
	return m.bufPaths[filepath.Join(m.dir, e.name)]
}

// pasteBuffer — Ctrl+V: вставить буфер в текущую папку (в фоне). Копия
// внутри той же папки — сразу keep both (нумерация); цель занята — меню
// совпадения (решение r/s/k действует на все совпадения этой вставки);
// вырезание — перемещение (на другой диск — копия, потом удаление). Вся
// вставка — одна запись журнала «pasted», вместе с решениями меню
// совпадения: Ctrl+Z отменяет её целиком. Папка вставки — та, где нажали
// Ctrl+V, даже если пока шла вставка, ушли в другую.
//
// Вырезанное после вставки остаётся в буфере, только пока не переехало:
// переехало всё — буфер пуст, и вторая вставка тихо ничего не делает.
func (m *model) pasteBuffer() {
	if m.busy() {
		return
	}
	dir, gen, touch := m.dir, m.bufGen, m.touch
	ready := m.bg.clip.last // Ctrl+C и сразу Ctrl+V: сперва пусть запишется
	m.runOp("paste", func(j *job) func(*model) {
		if ready != nil {
			<-ready
		}
		r := pasteFirst(dir, j)
		return func(m *model) { m.pasteApplied(gen, touch, r) }
	})
}

// pending — вставка или возвращение из корзины, которые ждут решения о
// совпадениях имён.
type pending struct {
	what    string       // copy, move, restore
	collide []transfer   // ждут решения
	cut     bool         // перенос, а не копия
	done    []pastedFile // уже на месте
	srcs    []string     // всё, что было в буфере
	bin     string       // корзина, из которой возвращаем; пусто — вставка
	fails   fails        // что уже не вышло
	touch   int          // сколько раз человек что-то нажал к началу вставки
}

// pasteRes — итог первой части вставки (до меню совпадения).
type pasteRes struct {
	empty   bool         // в буфере нечего вставлять
	srcs    []string     // что было в буфере
	cut     bool         // вырезано
	done    []pastedFile // вставлено
	collide []transfer   // ждут решения о совпадении имён
	left    []string     // вырезанное, что осталось в буфере (решать нечего)
	fails   fails
}

// transfer — один перенос вставки: что и куда. Место занято: replace —
// лежащее там уходит в корзину (old), number — вставка получает номер.
type transfer struct {
	src, dst        string
	replace, number bool
	old             *trashed
	mkdir           bool // папки для dst могло не стать — создать (корзина)
}

// ready — подготовить место назначения перед самым переносом.
func (t *transfer) ready() error {
	if t.mkdir {
		if err := os.MkdirAll(filepath.Dir(t.dst), 0o700); err != nil {
			return err
		}
	}
	switch {
	case t.number:
		t.dst = filepath.Join(filepath.Dir(t.dst), UniqueName(filepath.Dir(t.dst), filepath.Base(t.dst)))
	case t.replace && exists(t.dst): // место могли и освободить
		if err := replaceCheck(t.src, t.dst); err != nil {
			return err
		}
		old, err := trashOne(t.dst)
		if err != nil {
			return err
		}
		t.old = &old
	}
	return nil
}

// pasteFirst — первая часть вставки (в горутине): прочитать буфер,
// вставить всё, что не совпадает по имени; совпавшее ждёт решения.
func pasteFirst(dir string, j *job) pasteRes {
	srcs, cut, err := PasteBuffer()
	if errors.Is(err, errClipEmpty) {
		return pasteRes{empty: true}
	}
	r := pasteRes{srcs: srcs, cut: cut}
	if err != nil {
		r.fails.add(err)
		return r
	}
	j.name(pasteName(cut))
	here := realPath(dir)
	var todo []transfer
	for _, src := range srcs {
		if err := selfPaste(src, here); err != nil {
			r.fails.add(err)
			continue
		}
		base := filepath.Base(src)
		dst := filepath.Join(dir, base)
		if realPath(filepath.Dir(src)) == here { // та же папка (в том числе через ссылку)
			if cut {
				continue // перемещение на себя — ничего
			}
			dst = filepath.Join(dir, UniqueName(dir, base))
		}
		todo = append(todo, transfer{src: src, dst: dst})
	}
	todo, r.collide = splitTaken(todo) // одно имя из двух папок — тоже совпадение
	r.done = pasteAll(todo, cut, j, &r.fails)
	if j.canceled() != nil {
		r.collide = nil // отменили всю вставку — и вопрос о совпавших
	}
	if cut && len(r.collide) == 0 {
		var err error
		r.left, err = syncCut(srcs)
		r.fails.add(err)
	}
	return r
}

// pasteName — как называется вставка в строке операции.
func pasteName(cut bool) string {
	if cut {
		return "move"
	}
	return "copy"
}

// pasteAll — перенести всё из todo (вырезанное перемещается, остальное
// копируется); ответ — что теперь стоит на местах. Не вышло — заменённое
// возвращается из корзины на место. Отменили — остальное не начинается.
//
// Процент — один на всю вставку, поэтому размер считается заранее;
// перенос в пределах диска мгновенный, его не считаем. При переносе на
// другой диск оригиналы удаляются разом в конце, когда все копии точно на
// диске.
func pasteAll(todo []transfer, cut bool, j *job, f *fails) []pastedFile {
	for _, t := range todo {
		if !cut || otherDisk(t.src, filepath.Dir(t.dst)) {
			j.prepare(t.src)
		}
	}
	var done []pastedFile
	type copied struct {
		i int // место в done
		c *copier
	}
	var copies []copied
	for _, t := range todo {
		if j.canceled() != nil {
			break
		}
		if err := t.ready(); err != nil {
			f.add(err)
			continue
		}
		var c *copier
		var err error
		if cut {
			c, err = moveCopy(t.src, t.dst, j)
		} else {
			err = CopyAny(t.src, t.dst, j)
		}
		f.add(err)
		var part *partError
		if err != nil && !errors.As(err, &part) { // на месте ничего нет
			if t.old != nil {
				f.add(t.old.restore())
			}
			continue
		}
		// Оригинал ещё цел (c != nil) — пока это копия, а не перенос.
		done = append(done, pastedOf(t.src, t.dst, cut && c == nil, t.old))
		if c != nil {
			copies = append(copies, copied{len(done) - 1, c})
		}
	}
	if len(copies) == 0 {
		return done
	}
	saved := j.canceled()
	if saved == nil {
		saved = syncDisk(done[copies[0].i].dst, j)
	}
	if errors.Is(saved, errCanceled) {
		f.add(fmt.Errorf("canceled, originals kept: %d", len(copies)))
		return done
	}
	for _, k := range copies {
		err := k.c.dropOriginal(saved)
		f.add(err)
		done[k.i].cut = err == nil
	}
	return done
}

// otherDisk — src и папка dir на разных дисках.
func otherDisk(src, dir string) bool {
	a, err1 := os.Lstat(src)
	b, err2 := os.Stat(dir)
	if err1 != nil || err2 != nil {
		return false
	}
	ida, _ := hardLinked(a)
	idb, _ := hardLinked(b)
	return ida.dev != idb.dev
}

// opBuf — метка буфера после вставки. Пока она шла, человек мог
// скопировать другое — тогда метка уже его.
func (m *model) opBuf(gen int, paths []string, cut bool) {
	if m.bufGen == gen {
		m.setBuf(paths, cut)
	}
}

// pasteApplied — итог первой части вставки в модели: метка буфера,
// список, ошибка; есть совпадения — вставка ждёт решения (askCollide),
// иначе запись журнала.
func (m *model) pasteApplied(gen, touch int, r pasteRes) {
	if r.empty { // вставлять нечего — не ошибка
		m.opBuf(gen, nil, false)
		return
	}
	if r.srcs == nil { // буфер не прочитался: что в нём, неизвестно
		m.report(r.fails.text())
		return
	}
	left := r.srcs
	if r.cut && len(r.collide) == 0 {
		left = r.left
	}
	m.opBuf(gen, left, r.cut)
	m.reload()
	m.report(r.fails.text())
	if len(r.collide) == 0 {
		m.pushPasted(r.done)
		return
	}
	m.pend = pending{what: pasteName(r.cut), collide: r.collide, cut: r.cut, done: r.done, srcs: r.srcs, fails: r.fails, touch: touch}
}

// askCollide — вставка ждёт решения о совпадениях: меню открывается, как
// только человек свободен. Пока открыто поле, другое меню или вопрос, буквы
// меню ушли бы туда. Успел что-то нажать — первый Enter не считается:
// он был не про это.
func (m *model) askCollide() {
	if len(m.pend.collide) == 0 || !m.free() || m.op != nil {
		return
	}
	m.openMenu(menuCollide)
	if m.touch != m.pend.touch {
		m.deaf = time.Now().Add(enterGuard)
	}
}

// resolveCollide — решение о совпадениях имён этой вставки (в фоне): r —
// заменить (существующее уходит в корзину), s — пропустить, k — оставить
// оба (вставка получает номер). Журнал — одна запись на всю вставку. То
// же — для возвращения из корзины.
func (m *model) resolveCollide(dec string) {
	p, gen := m.pend, m.bufGen
	m.pend = pending{}
	m.runOp(p.what, func(j *job) func(*model) {
		var todo []transfer
		if dec != "s" {
			for _, t := range p.collide {
				t.replace, t.number = dec == "r", dec == "k"
				todo = append(todo, t)
			}
		}
		more := pasteAll(todo, p.cut, j, &p.fails)
		if p.bin != "" {
			done := append(p.done, settle(p.bin, more)...)
			return func(m *model) {
				m.pushPasted(done)
				m.reload()
				m.report(p.fails.text())
			}
		}
		done := append(p.done, more...)
		left := p.srcs
		if p.cut {
			var err error
			left, err = syncCut(p.srcs)
			p.fails.add(err)
		}
		return func(m *model) {
			m.pushPasted(done)
			m.opBuf(gen, left, p.cut)
			m.reload()
			m.report(p.fails.text())
		}
	})
}

// cancelCollide — Esc в меню совпадения: совпавшие остаются где были, то,
// что уже вставлено этой вставкой, остаётся (и отменяется Ctrl+Z);
// невставленное вырезанное остаётся в буфере.
func (m *model) cancelCollide() { m.resolveCollide("s") }

// pushPasted — запись журнала на всю вставку (если что-то вставлено).
func (m *model) pushPasted(done []pastedFile) {
	if len(done) > 0 {
		m.jr.push(pastedEntry(done))
	}
}

// errIntoItself — папку вставляют в неё саму или в её подпапку.
var errIntoItself = errors.New("can't paste a folder into itself")

// errReplaceSource — замена убрала бы в корзину сам источник (или папку,
// где он лежит).
var errReplaceSource = errors.New("can't replace the source itself")

// realPath — путь без ссылок (как его видит ядро); не вышло — как есть.
func realPath(p string) string {
	if r, err := filepath.EvalSymlinks(p); err == nil {
		return r
	}
	return filepath.Clean(p)
}

// within — p — это dir или лежит внутри dir.
func within(p, dir string) bool {
	return p == dir || strings.HasPrefix(p, dir+"/") || dir == "/"
}

// selfPaste — src — папка, а here (настоящий путь) — она сама или внутри
// неё: копия ходила бы по кругу, перенос невозможен. Источника нет —
// эта ошибка.
func selfPaste(src, here string) error {
	st, err := os.Lstat(src)
	if err != nil {
		return err
	}
	if st.IsDir() && within(here, realPath(src)) {
		return fmt.Errorf("%w: %s", errIntoItself, filepath.Base(src))
	}
	return nil
}

// replaceCheck — замена dst источником src не уберёт в корзину сам
// источник: dst — не он же и не папка, внутри которой он лежит.
func replaceCheck(src, dst string) error {
	if within(realPath(src), realPath(dst)) {
		return fmt.Errorf("%w: %s", errReplaceSource, filepath.Base(src))
	}
	s, err1 := os.Stat(src)
	d, err2 := os.Stat(dst)
	if err1 == nil && err2 == nil && os.SameFile(s, d) {
		return fmt.Errorf("%w: %s", errReplaceSource, filepath.Base(src))
	}
	return nil
}
