package main

import (
	"cmp"
	"encoding/json"
	"errors"
	"io/fs"
	"math"
	"os"
	"path/filepath"

	"mos/internal/lagebase"
)

// Настройки — как у других утилит: JSON в ~/.config/mos. Только то,
// где нет имён из базы: ширины и видимость панелей. Всё, что раскрывает
// содержимое базы (раскрытые папки, вкладки, журнал отмены), будет жить
// внутри архива, в .lagezentrum/.

// ConfFile — файл настроек, от домашней папки.
const ConfFile = lagebase.ConfFile

// settings — что запоминается между запусками. Нулевое значение — как при
// первом запуске: дерево видно, ширина по умолчанию.
type settings struct {
	TreeW    int  `json:"treeWidth,omitempty"` // ширина дерева; 0 — TreeWDef
	HideTree bool `json:"hideTree,omitempty"`  // дерево спрятано (меню Alt+V)
	SideW    int  `json:"sideWidth,omitempty"` // то же — у бокового меню таблицы (side.go)

	// Панель справа спрятана — отдельно для каждого типа файла (Alt+V, menu.go).
	// SideByType — уже отдельно: раньше у таблиц и графа было одно на двоих (hideSide), у
	// остальных — другое (hidePanel).
	HideSide    bool `json:"hideSide,omitempty"`  // база данных
	HidePanel   bool `json:"hidePanel,omitempty"` // заметка
	HideBericht bool `json:"hideBerichtPanel,omitempty"`
	HideBoard   bool `json:"hideBoardPanel,omitempty"`
	HideSuper   bool `json:"hideSuperPanel,omitempty"`
	HideGraph   bool `json:"hideGraphPanel,omitempty"`
	SideByType  bool `json:"sideByType,omitempty"`

	// Боковая панель заметки (notepanel.go): какие экраны выбраны и где линия между ними, в
	// тысячных высоты; нулевые — первые экраны и квадратный верх.
	Upper     string `json:"panelUpper,omitempty"`
	Lower     string `json:"panelLower,omitempty"`
	PanelLine int    `json:"panelSplit,omitempty"`

	Write bool `json:"write,omitempty"` // режим write; false — read (Ctrl+I, appmode.go)

	// Сортировка дерева (Ctrl+S, sort.go): ключ ("" — по имени) и обратный
	// ли порядок (Shift) — относительно порядка ключа по умолчанию.
	TreeSort string `json:"treeSort,omitempty"`
	TreeRev  bool   `json:"treeReverse,omitempty"`

	// Окно настроек (Alt+S, prefs.go). Нулевое значение — первый вариант.
	Theme      string `json:"theme,omitempty"`         // внутренняя тема (theme.PageThemes)
	TextW      int    `json:"textWidth,omitempty"`     // самая широкая колонка текста; TextFull — без предела
	PlainHeads bool   `json:"plainHeadings,omitempty"` // заголовки — не крупные
	Start      string `json:"startMode,omitempty"`     // режим при запуске: StartRead, StartWrite; "" — прежний
	Startup    string `json:"startup,omitempty"`       // стартовое окружение: StartupEmpty; "" — прежнее
	UndoDepth  int    `json:"undoDepth,omitempty"`     // сколько действий можно отменить

	// Новый пароль в базе паролей (Ctrl+G, passbase.go): длина; без символов.
	PassLen   int  `json:"passwordLength,omitempty"`
	PlainPass bool `json:"plainPasswords,omitempty"`

	// Где база (экран первого входа, setup.go): StoreArkan — в архиве
	// arkancrypt, StoreFolder — в папке Folder (полный путь); "" — базу
	// ещё не создавали.
	Store  string `json:"store,omitempty"`
	Folder string `json:"folder,omitempty"`
}

// Значения настроек, кроме первых: те — нулевые.
const (
	TextFull     = -1
	StartRead    = "read"
	StartWrite   = "write"
	StartupEmpty = "empty"
)

// textMax — самая широкая колонка текста в знаках.
func (s settings) textMax() int {
	switch {
	case s.TextW < 0:
		return math.MaxInt32
	case s.TextW == 0:
		return TextWMax
	}
	return max(s.TextW, TextWLeast)
}

// undoMax — сколько действий можно отменить.
func (s settings) undoMax() int { return cmp.Or(max(s.UndoDepth, 0), JournalMax) }

// passLen — длина нового пароля.
func (s settings) passLen() int { return cmp.Or(min(max(s.PassLen, 0), CellMax), PassLen) }

func confPath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ConfFile), nil
}

// loadSettings читает настройки. Файла нет — настройки по умолчанию.
func loadSettings() (settings, error) {
	var s settings
	path, err := confPath()
	if err != nil {
		return s, err
	}
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return s.byType(), nil
	}
	if err != nil {
		return s, err
	}
	err = json.Unmarshal(data, &s)
	return s.byType(), err
}

// byType — видимость панели — отдельно по типам: прежняя общая достаётся каждому.
func (s settings) byType() settings {
	if !s.SideByType {
		s.HideGraph = s.HideSide
		s.HideBericht, s.HideBoard, s.HideSuper = s.HidePanel, s.HidePanel, s.HidePanel
		s.SideByType = true
	}
	return s
}

// save записывает настройки.
func (s settings) save() error {
	path, err := confPath()
	if err != nil {
		return err
	}
	data, err := json.MarshalIndent(s, "", "\t")
	if err != nil {
		return err
	}
	return writeFile(path, append(data, '\n'))
}

// writeFile записывает файл атомарно: временный рядом, потом
// переименование — оборванная запись не оставит полфайла.
func writeFile(path string, data []byte) error { return writeFileMode(path, data, 0o644) }

// writeFileMode — записать файл целиком: во временный рядом и
// переименованием, с правами perm.
func writeFileMode(path string, data []byte, perm os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmp.Name(), perm); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}
