package database

import (
	"errors"
	"slices"
)

// Правка условий. Правило в списке называется путём: его номер, а внутри групп —
// ещё номера: [1 0] — первое в группе, которая стоит второй. Номера сдвигаются,
// поэтому вместе с путём называют и само правило: на его месте уже другое —
// ошибка, ничего не меняется.

// EditRules — изменить условия источника folder, а если он "" — фильтр вида
// view.
func (db *Database) EditRules(view, folder string, edit func([]Rule) ([]Rule, error)) error {
	var list *[]Rule
	if folder != "" {
		i := db.source(folder)
		if i < 0 {
			return errGone
		}
		db.Sources = slices.Clone(db.Sources)
		list = &db.Sources[i].Rules
	} else {
		i, err := db.FindView(view)
		if err != nil {
			return err
		}
		db.Views = slices.Clone(db.Views)
		list = &db.Views[i].Filter
	}
	out, err := edit(cloneRules(*list))
	if err == nil {
		err = checkRules(out)
	}
	if err != nil {
		return err
	}
	*list = out
	return nil
}

// rulesIn — список внутри группы group; [] — сам list.
func rulesIn(list *[]Rule, group []int) (*[]Rule, error) {
	for _, i := range group {
		if i < 0 || i >= len(*list) || (*list)[i].Group == "" {
			return nil, errGone
		}
		list = &(*list)[i].Rules
	}
	return list, nil
}

// ruleAt — список, где стоит правило was, и его номер там.
func ruleAt(list *[]Rule, at []int, was Rule) (*[]Rule, int, error) {
	if len(at) == 0 {
		return nil, 0, errGone
	}
	in, err := rulesIn(list, at[:len(at)-1])
	if err != nil {
		return nil, 0, err
	}
	i := at[len(at)-1]
	if i < 0 || i >= len(*in) || !sameRule((*in)[i], was) {
		return nil, 0, errGone
	}
	return in, i, nil
}

func sameRule(a, b Rule) bool {
	return a.Group == b.Group && a.Field == b.Field && a.Op == b.Op && a.Value == b.Value && slices.EqualFunc(a.Rules, b.Rules, sameRule)
}

// AddRule — ещё одно правило в конце группы group; ответ — и где оно.
func AddRule(list []Rule, group []int, r Rule) ([]Rule, []int, error) {
	in, err := rulesIn(&list, group)
	if err != nil {
		return nil, nil, err
	}
	*in = append(*in, r)
	return list, append(slices.Clone(group), len(*in)-1), nil
}

// SetRule — вместо правила was — r.
func SetRule(list []Rule, at []int, was, r Rule) ([]Rule, error) {
	in, i, err := ruleAt(&list, at, was)
	if err != nil {
		return nil, err
	}
	(*in)[i] = r
	return list, nil
}

// RemoveRule — убрать правило, группу — со всем, что в ней.
func RemoveRule(list []Rule, at []int, was Rule) ([]Rule, error) {
	in, i, err := ruleAt(&list, at, was)
	if err != nil {
		return nil, err
	}
	*in = slices.Delete(*in, i, i+1)
	return list, nil
}

// MoveRule — на строку выше (d < 0) или ниже, как строки на экране: рядом группа
// — внутрь неё, у края своей группы — наружу. Дальше некуда — остаётся на месте.
// Ответ — и где правило теперь.
func MoveRule(list []Rule, at []int, was Rule, d int) ([]Rule, []int, error) {
	in, i, err := ruleAt(&list, at, was)
	if err != nil {
		return nil, nil, err
	}
	up := at[:len(at)-1]
	next := i + 1
	if d < 0 {
		next = i - 1
	}
	if next < 0 || next >= len(*in) { // край списка
		if len(up) == 0 {
			return list, at, nil
		}
		*in = slices.Delete(*in, i, i+1)
		out, err := rulesIn(&list, up[:len(up)-1])
		if err != nil {
			return nil, nil, err
		}
		to := up[len(up)-1]
		if d > 0 {
			to++
		}
		*out = slices.Insert(*out, to, was)
		return list, append(slices.Clone(up[:len(up)-1]), to), nil
	}
	if (*in)[next].Group == "" {
		(*in)[i], (*in)[next] = (*in)[next], (*in)[i]
		return list, append(slices.Clone(up), next), nil
	}
	g := &(*in)[next].Rules
	to := 0
	if d < 0 {
		to = len(*g)
	}
	*g = slices.Insert(*g, to, was)
	*in = slices.Delete(*in, i, i+1)
	if d > 0 {
		next-- // группа поднялась на место правила
	}
	return list, append(slices.Clone(up), next, to), nil
}

// CountRules — сколько условий действует; группы — по тому, что внутри.
func CountRules(list []Rule) int {
	n := 0
	for _, r := range list {
		switch {
		case r.Group != "":
			n += CountRules(r.Rules)
		case r.Active():
			n++
		}
	}
	return n
}

// KindIn — вид поля в условиях: столбца, а нет его — какой подошёл бы свойству
// (Loose).
func (db Database) KindIn(field string, loose map[string]Kind) Kind {
	if k, ok := loose[field]; ok && field != "tags" {
		return k
	}
	return db.kind(field)
}

// SetSource — источник from теперь — папка to; его условия остаются.
func (db *Database) SetSource(from, to string) error {
	i := db.source(from)
	switch {
	case i < 0:
		return errGone
	case from == to:
		return nil
	case db.source(to) >= 0:
		return errors.New("already a source")
	}
	if err := checkFolder(to); err != nil {
		return err
	}
	db.Sources = slices.Clone(db.Sources)
	db.Sources[i].Folder = to
	if db.NewFiles == from {
		db.NewFiles = to
	}
	return nil
}

// MoveSource — передвинуть источник.
func (db *Database) MoveSource(folder string, d int) error {
	db.Sources = slices.Clone(db.Sources)
	return move(db.Sources, func(s Source) bool { return s.Folder == folder }, d)
}
