package main

import (
	"errors"
	"os"
	"path/filepath"
	"slices"

	"mos/internal/database"
	"mos/internal/lagebase"
)

// listed — строка базы в окне: только имя, значений окно не держит.
type listed struct{ ID, Name string }

var (
	errNoBase = errors.New("no lagezentrum data")
	errNoPass = errors.New("no passbase in lagezentrum")
	errLocked = errors.New(lagebase.NoAccess)
	errNoRow  = errors.New("no such row")
)

// passFile — путь к базе паролей.
func passFile() (string, error) {
	set, err := lagebase.Load()
	if err != nil {
		return "", err
	}
	switch p := set.Locate(os.Getenv(lagebase.Env)); {
	case p.Locked:
		return "", errLocked
	case !p.Found:
		return "", errNoBase
	default:
		if rel := lagebase.FindPass(p.Path + "/"); rel != "" { // «/»: в архиве это ссылка
			return filepath.Join(p.Path, rel), nil
		}
		return "", errNoPass
	}
}

func readPass() (path string, db database.Database, err error) {
	if path, err = passFile(); err != nil {
		return
	}
	data, err := os.ReadFile(path)
	if err == nil {
		db, err = database.ParseFile(path, string(data))
	}
	return
}

// listRows — имена строк по алфавиту и файл, из которого они.
func listRows() (path string, out []listed, err error) {
	path, db, err := readPass()
	if err != nil {
		return path, nil, err
	}
	for _, r := range db.Records {
		out = append(out, listed{r.ID, r.Name})
	}
	slices.SortStableFunc(out, func(a, b listed) int { return database.CompareText(a.Name, b.Name) })
	return path, out, nil
}

// readRow — строка id целиком, какая она сейчас. Столбцы — в порядке первого
// вида, спрятанные в таблице тоже; без тех, которым в кармане не место.
func readRow(id string) (entry, error) {
	_, db, err := readPass()
	if err != nil {
		return entry{}, err
	}
	i := slices.IndexFunc(db.Records, func(r database.Record) bool { return r.ID == id })
	if i < 0 {
		return entry{}, errNoRow
	}
	r := db.Records[i]
	e := entry{ID: r.ID, Name: r.Name}
	for _, f := range db.Fields(0) {
		if v := r.Values[f.Name]; db.InPocket(f.Name) && !v.Empty() {
			e.Values = append(e.Values, value{f.Name, db.KindOf(f.Name), v})
		}
	}
	return e, nil
}
