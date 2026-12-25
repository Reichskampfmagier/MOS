package main

// Разбор rc-файла: где в нём алиасы и какие из них можно менять. Менять
// можно только простую строку — «alias имя=значение» целиком в одной строке
// и без ничего лишнего. Всё остальное (пояснение после #, второй алиас,
// $'…', алиас на несколько строк) утилита показывает, но не трогает: при
// записи смысл такой строки легко потерять.

import (
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// entry — одно определение алиаса в файле.
type entry struct {
	name   string
	value  string // команда, как её поймёт оболочка; у locked — текст из файла
	line   int    // 1-based номер строки
	raw    string // строка файла целиком: по ней правка находит её в свежем файле
	locked bool   // не простая строка: менять только руками
}

var (
	// aliasRe — строка «alias имя=значение»; имя парсится мягко (любое
	// без пробела и '='), чтобы показывать то, что есть в файле, даже
	// если утилита такое имя создать не даст.
	aliasRe = regexp.MustCompile(`^(\s*alias\s+([^=\s]+)=)(.*)$`)
	// nameRe — имя, которое утилита готова создать: идентификатор шелла.
	nameRe = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
	// heredocRe — начало here-документа: <<EOF, <<-'EOF'.
	heredocRe = regexp.MustCompile(`^<<(-?)[ \t]*(?:'([^']+)'|"([^"]+)"|\\?([A-Za-z0-9_.]+))`)
)

// reserved — служебные слова bash и zsh: алиас с таким именем ломает в
// rc-файле всё, что ниже него. alias — чтобы работали следующие алиасы.
var reserved = []string{
	"if", "then", "elif", "else", "fi", "case", "esac", "for", "select", "while", "until",
	"do", "done", "in", "function", "time", "coproc", "foreach", "end", "repeat", "nocorrect", "alias",
}

// validName — можно ли это имя использовать в поле ввода утилиты.
func validName(name string) bool { return nameRe.MatchString(name) && !slices.Contains(reserved, name) }

// parseAliases — определения алиасов в строках файла, по порядку.
func parseAliases(lines []string) []entry {
	var out []entry
	inner := innerLines(lines)
	for i, ln := range lines {
		m := aliasRe.FindStringSubmatch(ln)
		if m == nil {
			continue
		}
		e := entry{name: m[2], line: i + 1, raw: ln}
		value, ok := shellWord(m[3])
		if ok && !inner[i] && !strings.ContainsAny(e.name, "'\"\\$`;&|<>(){}[]*?#!") {
			e.value = value
		} else {
			e.value, e.locked = strings.TrimSpace(m[3]), true
		}
		out = append(out, e)
	}
	return out
}

// homeRe — $HOME и ${HOME}: единственная подстановка, которую можно
// оставить в команде текстом. Домашняя папка одна и та же и при загрузке
// файла, и при запуске алиаса; остальное к запуску может стать другим.
// Но не рядом с «'» и «\» в самой команде: там $HOME остался бы буквами.
var homeRe = regexp.MustCompile(`^\$(?:\{HOME\}|HOME(?:[^A-Za-z0-9_]|$))`)

// shellWord — значение алиаса по правилам оболочки: куски в одинарных и
// двойных кавычках, знаки через «\» и простой текст, склеенные вместе.
// ok = false — это не одно готовое слово: дальше в строке есть что-то ещё,
// кавычка не закрыта или значение вычисляется при загрузке файла.
func shellWord(s string) (value string, ok bool) {
	var b strings.Builder
	quoted := false // внутри двойных кавычек
	home := false   // была подстановка $HOME
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c == '$':
			if !homeRe.MatchString(s[i:]) {
				return "", false
			}
			home = true
			b.WriteByte(c)
		case c == '`':
			return "", false
		case c == '"':
			quoted = !quoted
		case c == '\\':
			i++
			if i == len(s) {
				return "", false // продолжение на следующей строке
			}
			if quoted && !strings.ContainsRune("$`\"\\", rune(s[i])) {
				b.WriteByte('\\') // в двойных кавычках «\» перед обычным знаком — сам знак
			}
			b.WriteByte(s[i])
		case quoted:
			b.WriteByte(c)
		case c == '\'':
			n := strings.IndexByte(s[i+1:], '\'')
			if n < 0 {
				return "", false
			}
			b.WriteString(s[i+1 : i+1+n])
			i += n + 1
		case c == ' ' || c == '\t':
			if strings.TrimLeft(s[i:], " \t") != "" {
				return "", false // комментарий или ещё одно слово
			}
			i = len(s)
		case strings.IndexByte(";&|<>()*?[]{}~!", c) >= 0 || c == '=' && i == 0:
			return "", false // конец команды или подстановка
		default:
			b.WriteByte(c)
		}
	}
	value = b.String()
	if quoted || home && strings.ContainsAny(value, `'\`) {
		return "", false
	}
	return value, utf8.ValidString(value) && !strings.ContainsFunc(value, unicode.IsControl)
}

// innerLines — какие строки начинаются внутри чужого текста: незакрытых
// кавычек, here-документа или продолжения строки после «\». «alias» там —
// не команда.
func innerLines(lines []string) []bool {
	inner := make([]bool, len(lines))
	quote := byte(0) // открытая кавычка: ' или ", $ — для $'…'
	joined := false  // прошлая строка кончилась на «\»
	for i := 0; i < len(lines); i++ {
		inner[i] = inner[i] || quote != 0 || joined
		joined = false
		ln, docs := lines[i], [][]string(nil)
		for j := 0; j < len(ln); j++ {
			c := ln[j]
			switch {
			case quote == '\'':
				if c == '\'' {
					quote = 0
				}
			case c == '\\':
				joined = j == len(ln)-1
				j++
			case quote == '"' && c == '"', quote == '$' && c == '\'':
				quote = 0
			case quote != 0:
			case c == '"':
				quote = c
			case c == '\'':
				quote = c
				if j > 0 && ln[j-1] == '$' {
					quote = '$'
				}
			case c == '#' && (j == 0 || strings.IndexByte(" \t;&|(`", ln[j-1]) >= 0):
				j = len(ln) // комментарий
			case strings.HasPrefix(ln[j:], "<<<"):
				j += 2
			case c == '<':
				if m := heredocRe.FindStringSubmatch(ln[j:]); m != nil {
					docs = append(docs, m)
					j += len(m[0]) - 1
				}
			}
		}
		for _, m := range docs {
			end := heredocEnd(lines, i+1, m[2]+m[3]+m[4], m[1] == "-")
			if end < 0 {
				continue // не here-документ, а, например, сдвиг в $((1<<2))
			}
			for i < end {
				i++
				inner[i] = true
			}
		}
	}
	return inner
}

// heredocEnd — строка, на которой кончается here-документ; -1 — такой нет.
func heredocEnd(lines []string, from int, word string, tabs bool) int {
	for i := from; i < len(lines); i++ {
		ln := lines[i]
		if tabs {
			ln = strings.TrimLeft(ln, "\t")
		}
		if ln == word {
			return i
		}
	}
	return -1
}

// quoteValue — значение для записи в файл: всегда в одинарных кавычках,
// вложенные одинарные экранируются идиомой: закрыть, экранировать, открыть.
func quoteValue(value string) string {
	return "'" + strings.ReplaceAll(value, "'", `'\''`) + "'"
}
