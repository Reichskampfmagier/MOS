package sheet

import "testing"

// Цифры — число, остальное — текст; дата, процент и деньги — только в своём формате.
func TestRead(t *testing.T) {
	t.Parallel()
	const text = "текст"
	for _, c := range []struct {
		typ  Type
		in   string
		want string // general числа; text — текст
	}{
		{None, "12", "12"}, {None, "-3.50", "-3.5"}, {None, "0.5", "0.5"}, {None, ".5", "0.5"}, {None, " 7 ", "7"},
		{None, "12,5", "12.5"}, {None, "1,000", "1000"}, {None, "1,000,000.25", "1000000.25"},
		{None, "0,125", "0.125"}, {None, "1234,567", "1234.567"}, {None, "1,00", "1"},
		{None, "15%", text}, {None, "24-12-1990", text}, {None, "007", text}, {None, "$5", text}, {None, "1e5", text},
		{None, "+49", text}, {None, "1,000,00", text}, {None, "", text}, {None, "-", text}, {None, "1.2.3", text},
		{None, "4111111111111111", text}, {None, "TRUE", text},
		{Text, "12", text},
		{Number, "007", "7"}, {Number, "много", text},
		{Percent, "15", "0.15"}, {Percent, "15%", "0.15"}, {Percent, "7,5 %", "0.075"},
		{Money, "$1,000", "1000"}, {Money, "12.50 ₽", "12.5"}, {Money, "€ 3", "3"},
		{Date, "24-12-1990", "33231"}, {Date, "24.12.1990", "33231"}, {Date, "1990-12-24", "33231"}, {Date, "24-12-1990 12:00", "33231.5"},
		{Date, "31-02-2026", text}, {Date, "15", text},
	} {
		got := text
		if v, ok := (Format{Type: c.typ}).read(c.in, false); ok {
			got = general(v)
		}
		if got != c.want {
			t.Errorf("%s, набрано %q: %s, нужно %s", Types[c.typ], c.in, got, c.want)
		}
	}
}

// Поле правки показывает то, что прочтётся в то же число.
func TestWriteBack(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		typ  Type
		v    float64
		want string
	}{
		{None, 0.1 + 0.2, "0.3"}, {None, 1000, "1000"}, {Percent, 0.15, "15%"}, {Percent, 0.07, "7%"}, {Date, 33231, "24-12-1990"}, {Date, 33231.5, "24-12-1990 12:00"},
		{Money, 12.5, "12.5"},
	} {
		f := Format{Type: c.typ}
		s := f.write(c.v, false)
		if back, ok := f.read(s, false); s != c.want || !ok || general(back) != general(c.v) {
			t.Errorf("%s %v: %q, обратно %v %v", Types[c.typ], c.v, s, back, ok)
		}
	}
}

// Свой формат узнаётся обратно, чужой — ближайшим видом.
func TestFormatCode(t *testing.T) {
	t.Parallel()
	for _, f := range []Format{{}, {Type: Text}, {Type: Number, Decimals: 2}, {Type: Number}, {Type: Percent, Decimals: 1}, {Type: Date},
		{Type: Money, Currency: "₽"}, {Type: Money, Currency: "$", Decimals: 2}} {
		if got := readCode(f.code()); got != f {
			t.Errorf("%q: %+v, нужно %+v", f.code(), got, f)
		}
	}
	for code, want := range map[string]Format{
		`_("$"* #,##0.00_);_("$"* \(#,##0.00\)`: {Type: Money, Currency: "$", Decimals: 2},
		`[$€-407]#,##0`:                         {Type: Money, Currency: "€"},
		`[$CHF] 0.0`:                            {Type: Money, Decimals: 1},
		`m/d/yy h:mm`:                           {Type: Date},
		`[Red]0.00`:                             {Type: Number, Decimals: 2},
		`[$-409]d-mmm`:                          {Type: Date},
		`General`:                               {},
	} {
		if got := readCode(code); got != want {
			t.Errorf("%q: %+v, нужно %+v", code, got, want)
		}
	}
}
