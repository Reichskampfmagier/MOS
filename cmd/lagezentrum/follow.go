package main

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"magicos/internal/database"
)

// Базы данных идут за папками: папку переименовали или перенесли — источники,
// new files и условия по папке во всех базах знают её новое место. Отмена
// переноса — такой же перенос, только обратно. Делает это сама операция дерева
// (doOp), поэтому работает и для баз, которые не открыты.

// dbFiles — файлы баз меняют и таблица (в своей очереди), и дерево: по одному,
// иначе одна правка затёрла бы другую. Под замком нельзя ждать очередь Neovim.
var dbFiles sync.Mutex

// followDatabases — папки переехали (moves, уже на новом месте). Ответ — сколько
// баз, где эти папки названы, исправить не вышло.
func followDatabases(base string, moves [][2]string) error {
	var dirs [][2]string
	for _, mv := range moves {
		if st, err := os.Stat(filepath.Join(base, mv[1])); err == nil && st.IsDir() && !strings.HasSuffix(mv[1], LayersExt) {
			dirs = append(dirs, mv)
		}
	}
	if len(dirs) == 0 {
		return nil
	}
	var files []string
	walkFolders(base, func(dir string, list []fs.DirEntry) {
		for _, d := range list {
			if !d.IsDir() && !strings.HasPrefix(d.Name(), ".") && isTable(d.Name()) {
				files = append(files, filepath.Join(dir, d.Name()))
			}
		}
	})
	dbFiles.Lock()
	defer dbFiles.Unlock()
	failed := 0
	for _, p := range files {
		text, err := readIn(base, p)
		if err != nil {
			failed++
			continue
		}
		db, err := database.Parse(text)
		if err != nil {
			for _, mv := range dirs { // непонятный файл мешает, только если речь в нём об этих папках
				if strings.Contains(text, filepath.Base(mv[0])) {
					failed++
					break
				}
			}
			continue
		}
		if !db.Follow(dirs) {
			continue
		}
		if text, err = db.Format(); err == nil {
			err = writeIn(base, p, text)
		}
		if err != nil {
			failed++
		}
	}
	if failed > 0 {
		return notFollowed(failed)
	}
	return nil
}

// notFollowed — столько баз не узнали, что папка переехала.
type notFollowed int

func (n notFollowed) Error() string { return countOf(int(n), "database") + " not updated" }
