package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"mos/internal/database"
)

// База паролей одна: вторая не появляется ни созданием, ни переименованием,
// ни отменой; саму её можно переименовать и перенести.
func TestOnePassbase(t *testing.T) {
	b := t.TempDir()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	no := func(what string, err error) {
		t.Helper()
		if err == nil || !strings.Contains(err.Error(), "only one passbase") {
			t.Errorf("%s: %v", what, err)
		}
	}
	must(createIn(b, "папка", true))
	must(createIn(b, "а.md", false))
	must(createIn(b, "папка/мои.passbase", false))
	no("вторая", createIn(b, "ещё.passbase", false))
	no("переименование", moveIn(b, "а.md", "а.PASSBASE"))
	must(moveIn(b, "папка/мои.passbase", "папка/другие.passbase"))

	link := filepath.Join(t.TempDir(), "ссылка") // база у arkancrypt — ссылка
	must(os.Symlink(b, link))
	no("через ссылку", createIn(link, "ещё.passbase", false))

	name, err := trashItem(b, "папка") // удалённая вместе с папкой не мешает
	must(err)
	must(createIn(b, "новые.passbase", false))
	no("возврат второй", restoreItem(b, name, "папка"))
	must(os.Remove(filepath.Join(b, "новые.passbase")))
	must(restoreItem(b, name, "папка"))
	if p := findPass(b); p != "папка/другие.passbase" {
		t.Errorf("нашлась %q", p)
	}
}

// В меню: база паролей уже есть — сразу отказ, поле имени не открывается;
// удалили — снова можно.
func TestPassbaseMenu(t *testing.T) {
	b := treeBase(t)
	m := treeModel(t, b)
	m.focus = focusTree
	p := tea.KeyPressMsg{Code: 'p', Text: "p"}
	m = dkeys(t, dkeys(t, dkeys(t, at(t, m, "а.md"), ctrlA, p), txt("мои")...), enterKey)
	if m.err != "" || !has(t, filepath.Join(b, "мои.passbase")) {
		t.Fatalf("первая: %q", m.err)
	}
	m.focus = focusTree
	m = dkeys(t, m, ctrlA, p)
	if m.tree.field != nil || m.tree.create || !strings.Contains(m.err, "мои.passbase") {
		t.Errorf("вторая: поле %v, ошибка %q", m.tree.field, m.err)
	}
	m = dkeys(t, at(t, m, "мои.passbase"), keyX, enterKey)
	m.focus = focusTree
	if m = dkeys(t, m, ctrlA, p); m.tree.field == nil {
		t.Errorf("после удаления: %q", m.err)
	}
}

// safe — база паролей с двумя строками на экране, в write.
func safe(t *testing.T, w, h int) model {
	t.Helper()
	b := treeBase(t)
	db := database.NewPass()
	if err := db.AddColumn(database.Column{Name: "code", Kind: database.Totp}, 0); err != nil {
		t.Fatal(err)
	}
	for _, r := range [][3]string{{"mail", "ivan", "GEZDGNBVGY3TQOJQGEZDGNBVGY3TQOJQ"}, {"bank", "x[[заметка]]", ""}} {
		id := db.AddRecord(r[0], 0)
		if err := errors.Join(db.Set(id, "login", r[1]), db.Set(id, "password", "p-"+r[0]), db.Set(id, "code", r[2])); err != nil {
			t.Fatal(err)
		}
	}
	text, err := db.Format()
	if err != nil {
		t.Fatal(err)
	}
	put(t, b, "мои.passbase", text)
	passNow = func() time.Time { return time.Unix(59, 0) }
	t.Cleanup(func() { passNow = time.Now })
	m := treeModel(t, b)
	m.width, m.height, m.open, m.focus, m.set.Write, m.set.HideSide = w, h, true, focusEditor, true, true
	m.setup.ticking = true
	m.tabs, m.nums = []string{"мои.passbase"}, []int{1}
	m = drive(t, m, nil)
	if tb := m.shownTable(); tb == nil || tb.err != "" || len(tb.rows) != 2 {
		t.Fatalf("%+v", tb)
	}
	m.shownTable().ticking = true // без тиков кода
	return m
}

// Значения видны только у выбранной строки, и только пока фокус здесь.
func TestPassbaseMask(t *testing.T) {
	m := safe(t, 140, 14)
	look := func(m model, seen, not string) {
		t.Helper()
		s := strings.Join(tableText(m), "\n")
		for _, x := range strings.Fields(seen) {
			if !strings.Contains(s, x) {
				t.Errorf("нет %q:\n%s", x, s)
			}
		}
		for _, x := range strings.Fields(not) {
			if strings.Contains(s, x) {
				t.Errorf("видно %q:\n%s", x, s)
			}
		}
	}
	look(m, "mail bank "+PassMask, "ivan p- GEZD 287082")
	m = on(t, m, "mail", "password")
	look(m, "ivan p-mail 287082 1s "+PassMask, "p-bank GEZD")
	m = tkeys(t, m, "down")
	look(m, "p-bank", "p-mail 287082")
	m.focus = focusTree
	look(m, PassMask, "p-bank p-mail")
	m.focus = focusEditor
	look(tkeys(t, m, "esc"), PassMask, "p-bank p-mail")
}

func TestPassbaseEdit(t *testing.T) {
	c := fakeClip(t)
	m := on(t, safe(t, 140, 14), "mail", "code")
	m = tkeys(t, m, "ctrl+c")
	if c.get() != "287082" {
		t.Errorf("скопировано %q", c.get())
	}
	m = tkeys(t, m, "enter ctrl+a") // в поле — сам ключ
	if s := string(m.shownTable().field.text); !strings.HasPrefix(s, "GEZDG") {
		t.Errorf("в поле %q", s)
	}
	m = tkeys(t, m, "esc '123 enter")
	if m.err == "" || m.shownTable().field == nil {
		t.Error("не ключ, а принят")
	}
	m = on(t, tkeys(t, m, "esc"), "mail", "password")
	m = tkeys(t, m, "enter ctrl+g")
	if s := string(m.shownTable().field.text); len(s) != PassLen {
		t.Errorf("новый пароль %q", s)
	}
	m = tkeys(t, m, "enter")
	r := m.shownTable().rows[m.shownTable().row]
	if s := r.Values["password"].String(); len(s) != PassLen || r.Name != "mail" {
		t.Errorf("записан %q", s)
	}
	m = tkeys(t, m, "ctrl+z")
	if s := m.shownTable().rows[m.shownTable().row].Values["password"].String(); s != "p-mail" {
		t.Errorf("после отмены %q", s)
	}
	m = tkeys(t, on(t, m, "mail", "file.name"), "ctrl+enter") // файла у строки не бывает
	if m.shownTable() == nil || m.shownTable().field != nil || len(m.shownTable().rows) != 2 {
		t.Error("строка стала заметкой")
	}
}

func TestNewPassword(t *testing.T) {
	for range 200 {
		s := newPassword(16, true)
		for _, k := range []string{passLower, passUpper, passDigits, passSigns} {
			if len(s) != 16 || !strings.ContainsAny(s, k) {
				t.Fatalf("%q без %q", s, k)
			}
		}
		if p := newPassword(PassLen, false); strings.ContainsAny(p, passSigns) || len(p) != PassLen {
			t.Fatalf("%q", p)
		}
	}
}

// Похожее на ссылку в пароле — не ссылка: переименование заметки его не меняет.
func TestPassbaseNoLinks(t *testing.T) {
	text := `{"version":1,"columns":[{"name":"p","kind":"text"}],"sources":[],"views":[{"name":"all"}],"records":[{"id":"1","name":"a","values":{"p":"[[заметка]]"}}]}`
	if l := linksOf("мои.passbase", text); len(l) > 0 {
		t.Error("ссылки", l)
	}
	if got, err := relink("мои.passbase", text, map[string]string{"заметка": "новая"}); got != text || err != nil {
		t.Error(got, err)
	}
}

// Ширина столбца не выдаёт длину паролей, а условие фильтра — сами пароли.
func TestPassbaseLeaks(t *testing.T) {
	m := safe(t, 200, 20)
	width := func() int { tb := m.shownTable(); return tb.widths[tb.column("password")] }
	was := width()
	m = tkeys(t, on(t, m, "mail", "password"), "enter ctrl+g enter")
	if w := width(); w != was {
		t.Errorf("столбец был %d, стал %d", was, w)
	}
	m = tkeys(t, m, "esc")
	tb := m.shownTable()
	save := func(m model, _ database.Rule) (model, tea.Cmd) { return m, nil }
	m.askValue(tb, &sideInput{}, tb.db, database.Rule{Field: "password", Op: database.Is}, database.Text, save)
	if in := tb.side.input; in == nil || len(in.list) != 0 {
		t.Errorf("в фильтре — значения: %+v", in)
	}
}

// Столбцу паролей в меню говорят, попадает ли он в карман; отмена возвращает.
func TestPassbasePocket(t *testing.T) {
	m := safe(t, 200, 30)
	m.set.HideSide, m.focus = false, focusSide
	m.shownTable().side.row = false
	m.shownTable().side.open[sideColumns] = true
	m = tkeys(t, row(t, m, "c:login"), "right")
	if s := menuText(m); strings.Count(s, "● in pocket") != 1 {
		t.Fatalf("\n%s", s)
	}
	m = tkeys(t, row(t, m, "p:login"), "enter")
	if db := m.shownTable().db; db.InPocket("login") || !db.InPocket("password") || !strings.Contains(menuText(m), "○ in pocket") {
		t.Errorf("\n%s", menuText(m))
	}
	if m = tkeys(t, m, "ctrl+z"); !m.shownTable().db.InPocket("login") {
		t.Error("отмена не вернула")
	}
	if m = tkeys(t, row(t, m, "c:file.name"), "right"); strings.Count(menuText(m), "in pocket") != 1 {
		t.Errorf("имя в кармане:\n%s", menuText(m))
	}
}
