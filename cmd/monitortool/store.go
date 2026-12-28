package main

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"mos/internal/safefile"
)

// Наборы мониторов — в ~/.config/mos/monitors.json. Рядом monitors.conf —
// то же для набора, который подключён сейчас, в синтаксисе sway: его
// подключает /etc/sway/config.d/50-mos-monitortool.conf, поэтому при входе и
// перечитывании настроек sway ставит мониторы сам. Путь — именно ~/.config:
// так он записан в include.
const (
	StoreFile = ".config/mos/monitors.json"
	SwayFile  = ".config/mos/monitors.conf"
)

// store — всё сохранённое.
type store struct {
	Sets     map[string]savedSet `json:"sets"`
	Monitors map[string]config   `json:"monitors"` // последние настройки каждого монитора
	Last     string              `json:"last"`     // какой набор был последним
	Fixed    bool                `json:"fixed"`    // столы закреплены за мониторами
	Block    int                 `json:"block"`
	Revert   *revertTo           `json:"revert,omitempty"` // куда вернуться, если на «keep?» не ответят
}

// revertTo — как стоял набор до опасного изменения.
type revertTo struct {
	Key string   `json:"key"`
	Set savedSet `json:"set"`
}

type savedSet struct {
	Monitors map[string]config `json:"monitors"`
	Blocks   []savedBlock      `json:"blocks,omitempty"`
}

type savedBlock struct {
	Monitor string `json:"monitor"`
	Size    int    `json:"size"`
	Block   int    `json:"block"`
}

func homePath(name string) (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, name), nil
}

// parseStore — сохранённое; пусто — ещё ничего нет.
func parseStore(b []byte) (store, error) {
	var st store
	if len(b) > 0 {
		if err := json.Unmarshal(b, &st); err != nil {
			return store{}, errors.New("~/" + StoreFile + " is broken: " + err.Error())
		}
	}
	if st.Sets == nil {
		st.Sets = map[string]savedSet{}
	}
	if st.Monitors == nil {
		st.Monitors = map[string]config{}
	}
	if !slices.Contains(blockSizes, st.Block) {
		st.Block = blockSizes[0]
	}
	return st, nil
}

func loadStore() (store, error) {
	p, err := homePath(StoreFile)
	if err != nil {
		return store{}, err
	}
	b, err := os.ReadFile(p)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return store{}, err
	}
	return parseStore(b)
}

// updateStore меняет сохранённое: служба и окно не затирают друг друга.
func updateStore(change func(*store)) error {
	p, err := homePath(StoreFile)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	return safefile.Update(p, 0o644, func(old []byte) ([]byte, error) {
		st, err := parseStore(old)
		if err != nil {
			return nil, err
		}
		change(&st)
		b, err := json.MarshalIndent(st, "", "\t")
		return append(b, '\n'), err
	})
}

func (st store) desks() desks { return desks{Fixed: st.Fixed, Size: st.Block} }

// key — по чему узнаётся набор: какие мониторы подключены.
func (s monitorSet) key() string {
	var ids []string
	for _, m := range s.Mons {
		ids = append(ids, m.ID)
	}
	slices.Sort(ids)
	return strings.Join(ids, " | ")
}

// put запоминает набор и последние настройки его мониторов.
func (st *store) put(s monitorSet) {
	for i, m := range s.Mons {
		if s.Conf[i].On {
			st.Monitors[m.ID] = s.Conf[i]
		}
	}
	st.Sets[s.key()], st.Last = s.saved(), s.key()
}

// putBlocks запоминает только раздачу столов: мониторы могут стоять не так,
// как сохранено (после win+alt+m).
func (st *store) putBlocks(s monitorSet) {
	old, known := st.Sets[s.key()]
	if !known {
		st.put(s)
		return
	}
	old.Blocks = s.saved().Blocks
	st.Sets[s.key()] = old
}

func (s monitorSet) saved() savedSet {
	saved := savedSet{Monitors: map[string]config{}}
	for i, m := range s.Mons {
		saved.Monitors[m.ID] = s.Conf[i]
	}
	for k, b := range s.Blocks {
		saved.Blocks = append(saved.Blocks, savedBlock{k.ID, k.Size, b})
	}
	slices.SortFunc(saved.Blocks, func(a, b savedBlock) int {
		if a.Size != b.Size {
			return a.Size - b.Size
		}
		return strings.Compare(a.Monitor, b.Monitor)
	})
	return saved
}

// fit — сохранённые настройки, пригодные для этого монитора: режима, которого
// у него нет, он не получит.
func (mon monitor) fit(c config) config {
	rates := mon.rates(c.W, c.H)
	switch {
	case rates == nil:
		rec := mon.recommended()
		c.W, c.H, c.Rate = rec.W, rec.H, rec.Rate
	case !slices.Contains(rates, c.Rate):
		c.Rate = nearestRate(rates, c.Rate)
	}
	if c.Scale < 0.5 || c.Scale > 10 {
		c.Scale = mon.bestScale()
	}
	if !slices.Contains(rotations, c.Rot) {
		c.Rot = 0
	}
	c.VRR, c.HDR = c.VRR && mon.HasVRR, c.HDR && mon.HasHDR
	return c
}

// want — как должен стоять набор, который подключён сейчас (live). added —
// подключили монитор, и такого набора ещё не было.
func (st store) want(live monitorSet) (s monitorSet, added bool) {
	s = live
	s.Conf, s.Blocks = slices.Clone(live.Conf), map[blockKey]int{}
	was := places{} // откуда брать соседство
	saved, known := st.Sets[live.key()]
	switch {
	case known:
	case len(st.Sets) == 0:
		// Первый запуск: всё остаётся, как настроено в sway.
		saved.Monitors = map[string]config{}
		for i, m := range live.Mons {
			saved.Monitors[m.ID] = live.Conf[i]
		}
	default:
		saved = st.Sets[st.Last] // кто остался — остаётся на месте
	}
	for _, b := range saved.Blocks {
		here := slices.ContainsFunc(s.Mons, func(m monitor) bool { return m.ID == b.Monitor })
		if here && slices.Contains(blockSizes, b.Size) && b.Block >= 0 && b.Block < blocks(b.Size) {
			s.Blocks[blockKey{b.Monitor, b.Size}] = b.Block
		}
	}
	for i, m := range s.Mons {
		c, ok := saved.Monitors[m.ID]
		if !ok {
			added = true
			if c, ok = st.Monitors[m.ID]; !ok {
				c = m.recommended()
			}
			c.On = true
		} else if c.On {
			was[i] = c.Pos
		}
		c = m.fit(c)
		c.Bright = live.Conf[i].Bright
		s.Conf[i] = c
	}
	if s.on() == 0 {
		for i := range s.Conf {
			s.Conf[i].On = true
		}
	}
	s.refit(was)
	return s, added
}

// withLid — крышка закрыта: монитор ноутбука не нужен, если есть другой.
func (s monitorSet) withLid(closed bool) monitorSet {
	if !closed {
		return s
	}
	s.Conf = slices.Clone(s.Conf)
	for i, m := range s.Mons {
		if m.Builtin && s.Conf[i].On && s.on() > 1 {
			was := s.places()
			s.Conf[i].On = false
			s.refit(was)
		}
	}
	return s
}

// underLid — что сохранить, если настраивали с закрытой крышкой: монитор
// ноутбука выключен только на время и в сохранённом остаётся включённым.
func (s monitorSet) underLid(closed bool, saved monitorSet) monitorSet {
	if !closed {
		return s
	}
	s.Conf = slices.Clone(s.Conf)
	now := s.places()
	hidden := false
	for i, m := range s.Mons {
		if m.Builtin && !s.Conf[i].On && saved.Conf[i].On {
			s.Conf[i], hidden = saved.Conf[i], true
		}
	}
	if !hidden {
		return s
	}
	full := s
	full.Conf = slices.Clone(s.Conf)
	full.refit(saved.places())
	if full.withLid(true).sameAs(monitorSet{Mons: s.Mons, Conf: withPlaces(s, now)}) {
		return full // остальных не переставляли: ноутбук — на прежней стороне
	}
	s.refit(now)
	return s
}

// withPlaces — настройки набора, где включены только стоящие в p.
func withPlaces(s monitorSet, p places) []config {
	out := slices.Clone(s.Conf)
	for i := range out {
		out[i].Pos, out[i].On = rect{}, false
		if r, ok := p[i]; ok {
			out[i].Pos, out[i].On = r, true
		}
	}
	return out
}

// swayConf — содержимое monitors.conf для набора s.
func swayConf(s monitorSet, d desks) string {
	lines := []string{"# monitortool MOS пишет этот файл сам: правки пропадут."}
	lines = append(lines, s.outputCmds()...)
	return strings.Join(append(lines, s.deskConf(d)...), "\n") + "\n"
}

// deskPart — строки о столах: sway меняет их, только перечитав настройки.
func deskPart(conf string) string {
	var out []string
	for _, l := range strings.Split(conf, "\n") {
		if strings.HasPrefix(l, "workspace ") {
			out = append(out, l)
		}
	}
	return strings.Join(out, "\n")
}
