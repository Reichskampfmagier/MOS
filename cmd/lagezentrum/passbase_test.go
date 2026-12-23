package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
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
	m = dkeys(t, at(t, m, "мои.passbase"), tea.KeyPressMsg{Code: 'x', Mod: tea.ModAlt}, enterKey)
	m.focus = focusTree
	if m = dkeys(t, m, ctrlA, p); m.tree.field == nil {
		t.Errorf("после удаления: %q", m.err)
	}
}
