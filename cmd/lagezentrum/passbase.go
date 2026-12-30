package main

import (
	"crypto/rand"
	"fmt"
	"io/fs"
	mathbig "math/big"
	"path/filepath"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"mos/internal/database"
	"mos/internal/totp"
)

// База паролей — одна на хранилище. Проверка — в самих операциях с файлами
// (createIn, moveIn, restoreItem), поэтому вторая не появится ни созданием,
// ни переименованием, ни отменой удаления. Положили снаружи — не трогаем.

// Показывается она таблицей (table.go): строки — только свои, столбцы — текст и ключи
// одноразовых кодов. Значения видны у выбранной строки, у остальных — PassMask.

// PassExt — окончание базы паролей.
const PassExt = database.PassExt

func isPass(name string) bool { return database.IsPass(name) }

// PassMask — вместо спрятанного значения; всегда одной длины: настоящую не выдаёт.
const PassMask = "********"

// passCodeW — ширина кода с остатком секунд: «492039  17s».
const passCodeW = 11

// passNow — время, по которому показан код; в тестах своё.
var passNow = time.Now

// passTickMsg — прошла секунда: код и остаток — новые.
type passTickMsg struct{ t *table }

// passCode — код по ключу v и сколько секунд он действует.
func passCode(v database.Value) (text string, odd bool) {
	code, left, err := totp.Code(v[0], passNow())
	if err != nil {
		return "not a key", true
	}
	return fmt.Sprintf("%s  %2ds", code, left/time.Second), false
}

// passOpen — значения выбранной строки сейчас видны: фокус в таблице или в панели, где о
// ней экран row.
func (m model) passOpen(t *table) bool {
	return m.focus == focusEditor || m.focus == focusSide && m.layout().open && t.side.row
}

// passTick — раз в секунду, пока на экране код.
func (m model) passTick(t *table) tea.Cmd {
	r, ok := t.onScreen()
	if !t.db.Pass || t.ticking || !ok || !m.passOpen(t) || !slices.ContainsFunc(t.db.Columns, func(c database.Column) bool {
		return c.Kind == database.Totp && !r.Values[c.Name].Empty()
	}) {
		return nil
	}
	t.ticking = true
	return tea.Every(time.Second, func(time.Time) tea.Msg { return passTickMsg{t} })
}

// Новый пароль: знаки каждого вида. Похожие друг на друга (l, 1, I, O, 0) не нужны: пароль
// иногда набирают руками.
const (
	passLower  = "abcdefghijkmnopqrstuvwxyz"
	passUpper  = "ABCDEFGHJKLMNPQRSTUVWXYZ"
	passDigits = "23456789"
	passSigns  = "!#$%&*+-=?@_~"
)

// PassLen — длина нового пароля по умолчанию.
const PassLen = 32

// newPassword — новый пароль: n знаков, хотя бы по одному каждого вида; signs — с символами.
func newPassword(n int, signs bool) string {
	kinds := []string{passLower, passUpper, passDigits}
	if signs {
		kinds = append(kinds, passSigns)
	}
	all := strings.Join(kinds, "")
	out := make([]byte, n)
	for {
		for i := range out {
			x, _ := rand.Int(rand.Reader, mathbig.NewInt(int64(len(all)))) // ошибки не бывает: crypto/rand
			out[i] = all[x.Int64()]
		}
		if !slices.ContainsFunc(kinds, func(k string) bool { return !strings.ContainsAny(string(out), k) }) {
			return string(out)
		}
	}
}

// onePass — отказ: база паролей уже есть, вот она.
func onePass(p string) error { return fmt.Errorf("only one passbase: %s", p) }

// findPass — база паролей в root (сам файл или где-то в папке), путь от
// root; "" — нет. Служебная папка базы не считается: там корзина.
func findPass(root string) string {
	found := ""
	filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		switch {
		case err != nil:
			return nil // нечитаемое пропускаем
		case d.IsDir():
			if p != root && d.Name() == MarkerDir {
				return fs.SkipDir
			}
		case isPass(d.Name()):
			found = filepath.Base(p)
			if rel, err := filepath.Rel(root, p); err == nil && rel != "." {
				found = rel
			}
			return fs.SkipAll
		}
		return nil
	})
	return found
}

// checkPass — можно ли файлу from ("" — новому) стать to.
func checkPass(base, from, to string) error {
	if !isPass(to) || isPass(from) {
		return nil
	}
	if p := findPass(base + "/"); p != "" { // «/» — база бывает ссылкой
		return onePass(p)
	}
	return nil
}

// passbase — база паролей среди прочитанных папок дерева; "" — не видно.
func (t treeState) passbase() string {
	for dir, list := range t.kids {
		if under(dir, ArchiveDir) {
			continue // в архиве — не в счёт
		}
		for _, e := range list {
			if !e.dir && isPass(e.name) {
				return filepath.Join(dir, e.name)
			}
		}
	}
	return ""
}
