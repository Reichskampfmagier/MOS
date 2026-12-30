package sheet

import "testing"

// Адреса в формуле сдвигаются вместе со вставкой, закреплённые — нет.
func TestShift(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		f    string
		c, r int
		want string
	}{
		{"SUM(B2:B6)", 1, 0, "SUM(C2:C6)"},
		{"$B$2*B$2*$B2", 1, 1, "$B$2*C$2*$B3"},
		{"A1", -1, 0, "#REF!"},
		{`IF(A1="B2",A1&"it's ""A1""",1)`, 0, 1, `IF(A2="B2",A2&"it's ""A1""",1)`},
		{"'Лист A1'!B2+Data!B2", 0, 1, "'Лист A1'!B3+Data!B3"},
		{"SUM(A:A)+SUM(3:4)", 1, 1, "SUM(B:B)+SUM(4:5)"},
		{"LOG10(A1)+ATAN2(1,A1)", 0, 1, "LOG10(A2)+ATAN2(1,A2)"}, // имя функции — не адрес
		{"rate1+tax_2+x.A1", 0, 1, "rate1+tax_2+x.A1"},           // имена диапазонов
		{"T1[[#All],[A1]]+A1", 0, 1, "T1[[#All],[A1]]+A2"},       // столбцы таблицы Excel
		{"1.5E3+A1", 0, 1, "1.5E3+A2"},
	} {
		if got := shiftFormula(c.f, c.c, c.r); got != c.want {
			t.Errorf("%s на %d,%d: %s, нужно %s", c.f, c.c, c.r, got, c.want)
		}
	}
}

// Вставка и удаление строк и столбцов: адреса показывают на те же ячейки, а на
// удалённые — #REF!.
func TestAdjust(t *testing.T) {
	t.Parallel()
	const on, other = "One", "Two"
	for _, c := range []struct {
		f, page string // формула и страница, где она стоит
		col     bool
		at, n   int
		want    string
	}{
		{"A1+A5", on, false, 3, 1, "A1+A6"},
		{"SUM(A1:A5)", on, false, 3, 1, "SUM(A1:A6)"},
		{"$B$5", on, false, 1, 1, "$B$6"},
		{"A5+One!A5", other, false, 3, 1, "A5+One!A6"},
		{"A2+A5", on, false, 2, -1, "#REF!+A4"},
		{"SUM(A2:A5)", on, false, 2, -1, "SUM(A2:A4)"},
		{"SUM(A2:A5)", on, false, 5, -1, "SUM(A2:A4)"},
		{"SUM(A2:A2)", on, false, 2, -1, "SUM(#REF!)"},
		{"One!B2", other, true, 2, -1, "One!#REF!"},
		{"SUM(B:D)+C1", on, true, 3, -1, "SUM(B:C)+#REF!"},
		{"SUM(B:D)", on, false, 3, -1, "SUM(B:D)"},
		{"SUM(2:4)", on, false, 1, 1, "SUM(3:5)"},
		{"one!A5", other, false, 3, 1, "one!A6"}, // имя страницы — без учёта регистра
	} {
		if got := adjustFormula(c.f, c.page, on, c.col, c.at, c.n); got != c.want {
			t.Errorf("%s на %s, %d%+d: %s, нужно %s", c.f, c.page, c.at, c.n, got, c.want)
		}
	}
}

func TestRenameInFormula(t *testing.T) {
	t.Parallel()
	for _, c := range []struct{ f, from, to, want string }{
		{"Data!A1+A1", "Data", "Итоги", "Итоги!A1+A1"},
		{"Data!A1", "data", "My page", "'My page'!A1"},
		{"'My page'!A1:B2", "My page", "it's", "'it''s'!A1:B2"},
		{"'it''s'!A1", "it's", "A1", "'A1'!A1"},
		{`"Data!A1"&Data2!A1`, "Data", "X", `"Data!A1"&Data2!A1`},
		{"SUM(Data!A:A)", "Data", "", "SUM(#REF!)"}, // страницу удалили
	} {
		if got := renameInFormula(c.f, c.from, c.to); got != c.want {
			t.Errorf("%s: %s, нужно %s", c.f, got, c.want)
		}
	}
}
