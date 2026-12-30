package sheet

import (
	"math"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Что набрано в ячейке. Сама программа ничего не угадывает: цифры — число, «=» в
// начале — формула, остальное — текст. Дата, процент и деньги — только там, где
// выбран такой формат; не подошло — остаётся текст.

// Type — вид значения ячейки, выбранный в окошке формата.
type Type int

const (
	None Type = iota
	Text
	Number
	Money
	Percent
	Date
)

// Types — виды по порядку окошка.
var Types = []string{"none", "text", "number", "money", "percent", "date"}

// Format — вид значения ячейки.
type Format struct {
	Type     Type
	Decimals int
	Currency string // «€»; у Money
	Bold     bool
	Align    string // "", "left", "center", "right"
}

// Currencies — валюты; первая — у нового формата денег.
var Currencies = []string{"€", "$", "£", "₽"}

// MaxDecimals — больше знаков после точки число и не хранит.
const MaxDecimals = 10

const dateLayout = "02-01-2006"

var (
	digitsRe    = regexp.MustCompile(`^[+-]?(\d+(\.\d*)?|\.\d+)$`)
	thousandsRe = regexp.MustCompile(`^[+-]?[1-9]\d{0,2}(,\d{3})+(\.\d*)?$`)
	commaRe     = regexp.MustCompile(`^[+-]?\d*,\d+$`)
	zerosRe     = regexp.MustCompile(`^[+-]?0\d`)
)

// maxDigits — длиннее (номер карты) число потеряло бы последние цифры.
const maxDigits = 15

// readNumber — число из набранного. Запятая перед ровно тремя цифрами отделяет
// тысячи, иначе — дробь: 12,5. loose — формат уже числовой: 007 — тоже число.
func readNumber(s string, loose bool) (float64, bool) {
	s = strings.TrimSpace(s)
	switch {
	case thousandsRe.MatchString(s):
		s = strings.ReplaceAll(s, ",", "")
	case commaRe.MatchString(s):
		s = strings.Replace(s, ",", ".", 1)
	}
	if !digitsRe.MatchString(s) || !loose && (zerosRe.MatchString(s) || s[0] == '+') {
		return 0, false
	}
	if n := strings.Trim(strings.Replace(strings.TrimLeft(s, "+-"), ".", "", 1), "0"); len(n) > maxDigits {
		return 0, false
	}
	v, err := strconv.ParseFloat(s, 64)
	return v, err == nil
}

// dateLayouts — как набирают дату; первая — как показывается.
var dateLayouts = []string{dateLayout, "2-1-2006", "2.1.2006", "2/1/2006", "2006-1-2"}

// readDate — дата из набранного, со временем через пробел или без.
func readDate(s string) (time.Time, bool) {
	s = strings.TrimSpace(s)
	for _, l := range dateLayouts {
		for _, clock := range []string{"", " 15:04", " 15:04:05"} {
			if t, err := time.Parse(l+clock, s); err == nil && t.Year() >= 1900 {
				return t, true
			}
		}
	}
	return time.Time{}, false
}

// epoch — нулевой день Excel; в книгах старого Mac — на 1462 дня позже.
var epoch = time.Date(1899, 12, 30, 0, 0, 0, 0, time.UTC)

const mac1904 = 1462

// toSerial — дата числом Excel; false — раньше марта 1900: там счёт Excel неверен.
func toSerial(t time.Time, mac bool) (float64, bool) {
	v := t.Sub(epoch).Hours() / 24
	if mac {
		v -= mac1904
	}
	return v, v >= 0 && (mac || v > 60)
}

// fromSerial — текст даты для правки.
func fromSerial(v float64, mac bool) (string, bool) {
	if mac {
		v += mac1904
	}
	if v <= 60 || v > 2958466 { // 31-12-9999
		return "", false
	}
	t := epoch.AddDate(0, 0, int(v)).Add(time.Duration(math.Round((v-math.Floor(v))*86400)) * time.Second)
	switch {
	case t.Second() != 0:
		return t.Format(dateLayout + " 15:04:05"), true
	case t.Hour() != 0 || t.Minute() != 0:
		return t.Format(dateLayout + " 15:04"), true
	}
	return t.Format(dateLayout), true
}

// read — число, которым набранное s станет в ячейке формата f; false — текст.
func (f Format) read(s string, mac bool) (float64, bool) {
	switch f.Type {
	case Text:
		return 0, false
	case Date:
		t, ok := readDate(s)
		if !ok {
			return 0, false
		}
		return toSerial(t, mac)
	case Percent:
		v, ok := readNumber(strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(s), "%")), true)
		return precise(v / 100), ok
	case Money:
		s = strings.TrimSpace(s)
		for _, c := range Currencies {
			s = strings.TrimSpace(strings.TrimSuffix(strings.TrimPrefix(s, c), c))
		}
	}
	return readNumber(s, f.Type != None)
}

// write — число v для правки: то, что read прочтёт обратно.
func (f Format) write(v float64, mac bool) string {
	switch f.Type {
	case Date:
		if s, ok := fromSerial(v, mac); ok {
			return s
		}
	case Percent:
		return general(precise(v*100)) + "%"
	}
	return general(v)
}

// precise — без хвоста двоичной дроби: 0.15, а не 0.15000000000000002.
func precise(v float64) float64 {
	v, _ = strconv.ParseFloat(strconv.FormatFloat(v, 'g', maxDigits, 64), 64)
	return v
}

// general — число без формата: столько знаков, сколько в нём есть.
func general(v float64) string {
	v = precise(v)
	if a := math.Abs(v); a >= 1e15 || a > 0 && a < 1e-9 {
		return strconv.FormatFloat(v, 'E', -1, 64)
	}
	return strconv.FormatFloat(v, 'f', -1, 64)
}

// code — формат Excel; пусто — без формата.
func (f Format) code() string {
	digits := ""
	if f.Decimals > 0 {
		digits = "." + strings.Repeat("0", f.Decimals)
	}
	switch f.Type {
	case Text:
		return "@"
	case Number:
		return "#,##0" + digits
	case Percent:
		return "0" + digits + "%"
	case Date:
		return "dd-mm-yyyy"
	case Money:
		sign := `"` + f.Currency + `"`
		return sign + "#,##0" + digits + ";-" + sign + "#,##0" + digits
	}
	return ""
}

// literalRe — в формате Excel: текст в кавычках, знак после «\» и «_», цвет и условие.
var literalRe = regexp.MustCompile(`"[^"]*"|\\.|_.|\*.|\[[^\]$]*\]`)

// readCode — вид по формату Excel, в том числе чужому: ближайший из наших.
func readCode(code string) Format {
	f := Format{}
	code, _, _ = strings.Cut(code, ";")
	for _, c := range Currencies {
		if strings.Contains(strings.ReplaceAll(code, "[$", "["), c) {
			f.Type, f.Currency = Money, c
			break
		}
	}
	if f.Type == None && strings.Contains(code, "[$") && !strings.Contains(code, "[$-") {
		f.Type = Money // другая валюта
	}
	bare := strings.ToLower(literalRe.ReplaceAllString(code, ""))
	if i := strings.Index(bare, "[$"); i >= 0 {
		if j := strings.Index(bare[i:], "]"); j > 0 {
			bare = bare[:i] + bare[i+j+1:]
		}
	}
	if _, after, ok := strings.Cut(bare, "."); ok {
		f.Decimals = min(len(after)-len(strings.TrimLeft(after, "0#?")), MaxDecimals)
	}
	switch {
	case f.Type == Money:
	case bare == "" || strings.Contains(bare, "general"):
	case strings.Contains(bare, "@"):
		f.Type = Text
	case strings.ContainsAny(bare, "ydhs") || strings.Contains(bare, "mm"):
		f.Type, f.Decimals = Date, 0
	case strings.Contains(bare, "%"):
		f.Type = Percent
	case strings.ContainsAny(bare, "0#?"):
		f.Type = Number
	}
	return f
}
