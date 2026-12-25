package main

import (
	"cmp"
	"math"
	"slices"
)

// Устройство графа: какие файлы держатся вместе и какие связи между ними главные.
//
//  1. Группы — файлы, связанные между собой теснее, чем с остальными (метод Лувена:
//     файл переходит к соседям, пока связей внутри групп становится больше, чем вышло
//     бы случайно; потом так же — группы целиком).
//  2. Ветви — из всех связей столько, чтобы всё связанное осталось связанным, и ни
//     одной лишней: дерево. Сначала каждый файл держится за того, у кого связей больше,
//     чем у него самого, — лучше из своей группы (так листья собираются у своей темы, а
//     не друг у друга); потом собранное соединяется связями между самыми крупными.
//
// По ветвям граф и раскладывается (graphsim.go), остальные связи его почти не тянут.

// graphBranches — какие из связей edges между n файлами — ветви, и в какой группе
// каждый файл.
func graphBranches(n int, edges [][2]int32) ([]bool, []int32) {
	group := graphGroups(n, edges)
	deg := make([]int32, n)
	for _, e := range edges {
		deg[e[0]]++
		deg[e[1]]++
	}
	// up — связь каждого файла с тем, за кого он держится; -1 — он сам крупнее соседей.
	up := make([]int32, n)
	for i := range up {
		up[i] = -1
	}
	near := func(a, b int32) int { return btoi(group[a] == group[b]) }
	for i, e := range edges {
		a, b := e[0], e[1]
		if deg[a] > deg[b] || deg[a] == deg[b] && a < b {
			a, b = b, a // a — меньший
		}
		if was := up[a]; was >= 0 {
			c := edges[was][0] + edges[was][1] - a
			if cmp.Or(near(a, b)-near(a, c), int(deg[b]-deg[c])) <= 0 {
				continue
			}
		}
		up[a] = int32(i)
	}
	order := make([]int32, len(edges))
	first := make([]bool, len(edges))
	for i := range order {
		order[i] = int32(i)
	}
	for _, i := range up {
		if i >= 0 {
			first[i] = true
		}
	}
	slices.SortStableFunc(order, func(i, j int32) int {
		a, b := edges[i], edges[j]
		return cmp.Or(btoi(first[j])-btoi(first[i]), cmp.Compare(deg[b[0]]+deg[b[1]], deg[a[0]]+deg[a[1]]))
	})
	root := make([]int32, n)
	for i := range root {
		root[i] = int32(i)
	}
	top := func(x int32) int32 {
		for root[x] != x {
			root[x] = root[root[x]]
			x = root[x]
		}
		return x
	}
	branch := make([]bool, len(edges))
	for _, i := range order {
		if a, b := top(edges[i][0]), top(edges[i][1]); a != b {
			root[a], branch[i] = b, true
		}
	}
	return branch, group
}

type groupLink struct {
	to int32
	w  float64
}

// graphGroups — группы файлов; номера — по порядку файлов, поэтому при тех же связях
// ответ тот же.
func graphGroups(n int, edges [][2]int32) []int32 {
	near := make([][]groupLink, n)
	for _, e := range edges {
		near[e[0]] = append(near[e[0]], groupLink{e[1], 1})
		near[e[1]] = append(near[e[1]], groupLink{e[0], 1})
	}
	group := make([]int32, n)
	for i := range group {
		group[i] = int32(i)
	}
	files := near
	total := 2 * float64(len(edges))
	for total > 0 {
		in, count := regroup(near, nil, total)
		if count == len(near) {
			break
		}
		for i := range group {
			group[i] = in[group[i]]
		}
		// Группа становится одной точкой: связи складываются, внутренние — петля.
		sum := make([]map[int32]float64, count)
		for i := range sum {
			sum[i] = map[int32]float64{}
		}
		for i, list := range near {
			for _, l := range list {
				sum[in[i]][in[l.to]] += l.w
			}
		}
		near = make([][]groupLink, count)
		for i, m := range sum {
			for to, w := range m {
				near[i] = append(near[i], groupLink{to, w})
			}
			slices.SortFunc(near[i], func(a, b groupLink) int { return cmp.Compare(a.to, b.to) })
		}
	}
	// Группы собирались целиком — отдельным файлам у соседей может быть теснее.
	group, _ = regroup(files, group, total)
	return group
}

// regroup — каждая точка переходит в группу, где ей теснее. Сначала группы — from, nil —
// каждая сама по себе. Ответ — новые номера
// и сколько групп вышло.
func regroup(near [][]groupLink, from []int32, total float64) (in []int32, count int) {
	n := len(near)
	in = make([]int32, n)
	weight, all := make([]float64, n), make([]float64, n)
	for i, list := range near {
		in[i] = int32(i)
		for _, l := range list {
			weight[i] += l.w
		}
		if from != nil {
			in[i] = from[i]
		}
		all[in[i]] += weight[i]
	}
	to := make([]float64, n) // сколько связей точки ведёт в группу
	for moved, pass := true, 0; moved && pass < 20; pass++ {
		moved = false
		for i, list := range near {
			was := in[i]
			for _, l := range list {
				to[in[l.to]] = 0
			}
			to[was] = 0
			for _, l := range list {
				if l.to != int32(i) {
					to[in[l.to]] += l.w
				}
			}
			all[was] -= weight[i]
			gain := func(g int32) float64 { return to[g] - all[g]*weight[i]/total }
			best, most := was, gain(was)+1e-9
			for _, l := range list {
				if g := in[l.to]; gain(g) > most {
					best, most = g, gain(g)+1e-9
				}
			}
			all[best] += weight[i]
			if best != was {
				in[i], moved = best, true
			}
		}
	}
	name := make([]int32, n)
	for i := range name {
		name[i] = -1
	}
	for i, g := range in {
		if name[g] < 0 {
			name[g] = int32(count)
			count++
		}
		in[i] = name[g]
	}
	return in, count
}

// spread — первые места файлов: каждая ветвь расходится от своего начала веером, и
// веера не пересекаются. Дерево за деревом, большие — ближе к середине; файлы без
// связей — кольцом вокруг. long — длина связи.
func spread(n int, edges [][2]int32, branch []bool, long func(edge int) float64) []vec {
	type way struct {
		to   int32
		edge int
	}
	near := make([][]way, n)
	for i, e := range edges {
		if branch[i] {
			near[e[0]] = append(near[e[0]], way{e[1], i})
			near[e[1]] = append(near[e[1]], way{e[0], i})
		}
	}
	size, from := make([]int, n), make([]int32, n)
	seen := make([]bool, n)
	// walk — файлы дерева с началом в root, каждый — после своего предка.
	walk := func(root int32) []int32 {
		list := []int32{root}
		from[root] = -1
		for i := 0; i < len(list); i++ {
			for _, x := range near[list[i]] {
				if x.to != from[list[i]] {
					from[x.to] = list[i]
					list = append(list, x.to)
				}
			}
		}
		for i := len(list) - 1; i >= 0; i-- {
			size[list[i]] = 1
			for _, x := range near[list[i]] {
				if x.to != from[list[i]] {
					size[list[i]] += size[x.to]
				}
			}
		}
		return list
	}
	var trees [][]int32
	for i := range n {
		if seen[i] {
			continue
		}
		list := walk(int32(i))
		root := int32(i) // середина дерева: ни одна ветвь от неё не больше половины
		for next := true; next; {
			next = false
			for _, x := range near[root] {
				if x.to != from[root] && size[x.to]*2 > len(list) {
					root, next = x.to, true
					break
				}
			}
		}
		for _, x := range list {
			seen[x] = true
		}
		trees = append(trees, walk(root))
	}
	slices.SortStableFunc(trees, func(a, b []int32) int { return len(b) - len(a) })

	pos := make([]vec, n)
	lo, wide := make([]float64, n), make([]float64, n) // веер файла: откуда и какой ширины
	var spots []vec                                    // занятые круги деревьев: x, y
	var radii []float64
	try, tried := 0, 0.0 // куда не встал один круг, не встанет и такой же
	for k, list := range trees {
		wide[list[0]] = 2 * math.Pi
		r := LinkLen / 2.0
		for i, x := range list {
			if i == 0 {
				size[x]--
			}
			at := lo[x]
			for _, w := range near[x] {
				if w.to == from[x] {
					continue
				}
				part := wide[x] * float64(size[w.to]) / float64(max(size[x]-btoi(i > 0), 1))
				lo[w.to], wide[w.to] = at, part
				at += part
				a, d := lo[w.to]+part/2, long(w.edge)
				pos[w.to] = vec{pos[x].x + d*math.Cos(a), pos[x].y + d*math.Sin(a)}
				r = max(r, math.Hypot(pos[w.to].x, pos[w.to].y)+LinkLen/2)
			}
		}
		// Место дерева — по спирали от середины, первое свободное.
		c := vec{}
		if r != tried {
			try, tried = 0, r
		}
		for ; k > 0; try++ {
			a, d := float64(try)*2.39996, LinkLen*math.Sqrt(float64(try))
			c = vec{d * math.Cos(a), d * math.Sin(a)}
			free := true
			for j, s := range spots {
				if math.Hypot(c.x-s.x, c.y-s.y) < r+radii[j] {
					free = false
					break
				}
			}
			if free {
				break
			}
		}
		spots, radii = append(spots, c), append(radii, r)
		for _, x := range list {
			pos[x] = vec{pos[x].x + c.x, pos[x].y + c.y}
		}
	}
	return pos
}
