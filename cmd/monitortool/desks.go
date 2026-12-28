package main

import (
	"fmt"
	"maps"
	"slices"
)

// Рабочие столы: 40 штук, четыре десятка по своему сочетанию клавиш.
const (
	Desks   = 40
	TenDesk = 10
)

// tenKeys — сочетание каждого десятка. Shift вместе с ним переносит окно.
var tenKeys = [Desks / TenDesk]string{"win", "win + ctrl", "win + alt", "win + ctrl + alt"}

// blockSizes — сколько столов может быть в блоке.
var blockSizes = []int{5, 10, 20}

// desks — режим столов: он один на все наборы мониторов.
type desks struct {
	Fixed bool
	Size  int
}

// blockKey — чей блок и при каком размере: у каждого размера раздача своя.
type blockKey struct {
	ID   string
	Size int
}

// blocks — сколько блоков такого размера.
func blocks(size int) int { return Desks / size }

// sizeFor — размер блока для n мониторов: если блоков на всех не хватает,
// пока действует меньший, а сохранённый не меняется.
func (d desks) sizeFor(n int) int {
	size := d.Size
	for _, s := range slices.Backward(blockSizes) {
		if s <= d.Size {
			size = s
			if blocks(s) >= n {
				break
			}
		}
	}
	return size
}

// desksText — столы блока: «6–10».
func desksText(size, b int) string { return fmt.Sprintf("%d–%d", b*size+1, (b+1)*size) }

// keysText — клавиши блока: «win + 6…0».
func keysText(size, b int) string {
	first := b * size
	out := ""
	for ten := first / TenDesk; ten*TenDesk < first+size; ten++ {
		from, to := max(first, ten*TenDesk), min(first+size, (ten+1)*TenDesk)
		if out != "" {
			out += ", "
		}
		out += fmt.Sprintf("%s + %d…%d", tenKeys[ten], (from%TenDesk+1)%TenDesk, to%TenDesk)
	}
	return out
}

// share — какой блок у каждого включённого монитора: свой прежний, а у
// остальных — первый свободный, слева направо по схеме. Блок выключенного
// монитора достаётся другому, только если больше нет.
func (s monitorSet) share(d desks) map[int]int {
	size := d.sizeFor(s.on())
	out, taken := map[int]int{}, map[int]bool{}
	order := s.places().order()
	for _, i := range order {
		if b, ok := s.Blocks[blockKey{s.Mons[i].ID, size}]; ok && !taken[b] {
			out[i], taken[b] = b, true
		}
	}
	off := map[int]bool{}
	for i, m := range s.Mons {
		if b, ok := s.Blocks[blockKey{m.ID, size}]; ok && !s.Conf[i].On {
			off[b] = true
		}
	}
	for _, i := range order {
		if _, ok := out[i]; ok {
			continue
		}
		free := -1
		for b := range blocks(size) {
			if !taken[b] && (free < 0 || off[free] && !off[b]) {
				free = b
			}
		}
		out[i], taken[free] = free, true
	}
	return out
}

// deal запоминает розданные блоки: монитор выключат или отключат — у
// остальных столы останутся прежними, а он потом получит свои обратно.
func (s *monitorSet) deal(d desks) (changed bool) {
	if !d.Fixed {
		return false
	}
	next := maps.Clone(s.Blocks)
	for i, b := range s.share(d) {
		next[blockKey{s.Mons[i].ID, d.sizeFor(s.on())}] = b
	}
	changed = !maps.Equal(next, s.Blocks)
	s.Blocks = next
	return changed
}

// give отдаёт блок b монитору i; был занят — мониторы меняются блоками.
func (s *monitorSet) give(d desks, i, b int) {
	now, size := s.share(d), d.sizeFor(s.on())
	s.Blocks = maps.Clone(s.Blocks)
	for j, was := range now {
		if was == b {
			now[j] = now[i]
		}
	}
	now[i] = b
	for j, nb := range now {
		s.Blocks[blockKey{s.Mons[j].ID, size}] = nb
	}
}
