package database

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"mos/internal/totp"
)

// База паролей (.passbase) — та же база, но строки живут только в ней:
// источников и сведений о файле нет, а видов столбцов два — текст и ключ
// одноразовых кодов. Читают её и lagezentrum, и passbase.

// PassExt — окончание базы паролей.
const PassExt = ".passbase"

// Totp — вид столбца: ключ, по которому считается одноразовый код.
const Totp Kind = "totp"

// PassKinds — виды столбцов базы паролей, в порядке меню.
var PassKinds = []Kind{Text, Totp}

// IsPass — файл с таким именем — база паролей.
func IsPass(name string) bool { return strings.HasSuffix(strings.ToLower(name), PassExt) }

// NewPass — новая база паролей: логин и пароль, остальное человек добавит сам.
func NewPass() Database {
	db := Database{Pass: true, Views: []View{{Name: FirstView}}}
	for _, c := range []Column{{Name: "login", Kind: Text}, {Name: "password", Kind: Text}} {
		db.Columns = append(db.Columns, c)
		db.Views[0].Fields = append(db.Views[0].Fields, Field{Name: c.Name})
	}
	return db
}

// ParseFile — разобрать файл name: базу данных или базу паролей.
func ParseFile(name, text string) (Database, error) {
	if !IsPass(name) {
		return Parse(text)
	}
	if strings.TrimSpace(text) == "" {
		return NewPass(), nil
	}
	return parseFile(text, true)
}

// Kinds — какими бывают столбцы этой базы, в порядке меню.
func (db Database) Kinds() []Kind {
	if db.Pass {
		return PassKinds
	}
	return Kinds
}

func (db Database) checkPass() error {
	if len(db.Sources) > 0 {
		return errors.New("passbase has no sources")
	}
	for _, v := range db.Views {
		if slices.ContainsFunc(v.Fields, func(f Field) bool { return slices.Contains(fileFields, f.Name) }) {
			return fmt.Errorf("view %q: passbase has no files", v.Name)
		}
	}
	return nil
}

// InPocket — попадает ли столбец в карман. Имя строки — никогда: в кармане оно и
// так подписано.
func (db Database) InPocket(column string) bool {
	i := db.column(column)
	return i >= 0 && !db.Columns[i].NoPocket
}

// SetPocket — показывать ли столбец в кармане.
func (db *Database) SetPocket(column string, on bool) error {
	i := db.column(column)
	if i < 0 {
		return fmt.Errorf("no column %q", column)
	}
	db.Columns = slices.Clone(db.Columns)
	db.Columns[i].NoPocket = !on
	return nil
}

// Secret — то, что вставится: у ключа — код на время now, у текста — он сам.
func (k Kind) Secret(v Value, now time.Time) (string, error) {
	if k != Totp || v.Empty() {
		return v.String(), nil
	}
	code, _, err := totp.Code(v[0], now)
	return code, err
}
