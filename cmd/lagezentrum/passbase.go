package main

import (
	"fmt"
	"io/fs"
	"path/filepath"
	"strings"
)

// База паролей — одна на хранилище. Проверка — в самих операциях с файлами
// (createIn, moveIn, restoreItem), поэтому вторая не появится ни созданием,
// ни переименованием, ни отменой удаления. Положили снаружи — не трогаем.

// PassExt — окончание базы паролей.
const PassExt = ".passbase"

func isPass(name string) bool { return strings.HasSuffix(strings.ToLower(name), PassExt) }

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
