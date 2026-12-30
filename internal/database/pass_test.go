package database

import (
	"strings"
	"testing"
	"time"
)

func TestPassbase(t *testing.T) {
	db, err := ParseFile("Мои.PASSBASE", "")
	if err != nil || !db.Pass || len(db.Columns) != 5 {
		t.Fatal(db, err)
	}
	for _, f := range db.Fields(0) {
		if f.Hidden || strings.HasPrefix(f.Name, FilePrefix) && f.Name != FileName {
			t.Error("столбец", f)
		}
	}
	id := db.AddRecord("почта", 0)
	if err := db.Set(id, "code", "jbsw y3dp ehpk 3pxp"); err != nil {
		t.Fatal(err)
	}
	if db.Set(id, "code", "123456") == nil {
		t.Error("код вместо ключа")
	}
	if db.AddColumn(Column{Name: "x", Kind: Number}, 0) == nil || db.SetKind("login", Date) == nil {
		t.Error("чужой вид столбца")
	}
	text, err := db.Format()
	if err != nil {
		t.Fatal(err)
	}
	back, err := ParseFile("Мои.passbase", text)
	if err != nil || back.Records[0].Values["code"].String() != "JBSWY3DPEHPK3PXP" {
		t.Error(back, err)
	}
	if _, err := ParseFile("а.database", text); err == nil {
		t.Error("totp в обычной базе")
	}
	if _, err := ParseFile("а.passbase", strings.Replace(text, `"sources": []`, `"sources": [{"folder":"Книги"}]`, 1)); err == nil {
		t.Error("источник в базе паролей")
	}
	if s, err := Totp.Secret(Value{"GEZDGNBVGY3TQOJQGEZDGNBVGY3TQOJQ"}, time.Unix(59, 0)); s != "287082" || err != nil {
		t.Error(s, err)
	}
	if s, _ := Text.Secret(Value{" a, b"}, time.Now()); s != " a, b" {
		t.Errorf("%q", s)
	}
}
