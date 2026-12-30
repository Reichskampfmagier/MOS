// Правила круга кармана (PocketModel.qml).
import QtQuick
import QtTest
import "../mos"

TestCase {
	id: t
	name: "Pocket"
	property var m: null

	Component { id: comp; PocketModel {} }

	function make(n) { m = createTemporaryObject(comp, t); m.columns = Array.from({ length: n }, (_, i) => "c" + i); return m }

	function test_mouse() {
		make(4)
		m.point(3, 3, 20); compare(m.sel, -1, "середина")
		m.point(0, -50, 20); compare(m.sel, 0)
		m.point(50, 4, 20); compare(m.sel, 1)
		m.point(-50, 4, 20); compare(m.sel, 3)
		m.point(3, 3, 20); compare(m.sel, -1, "вернулись в середину — снова ничего")
	}
	function test_one() { make(1); m.point(0, 50, 20); compare(m.sel, 0); m.arrow(180); compare(m.sel, 0) }
	function test_first_arrow_is_direct() {
		make(8)
		for (const [a, i] of [[-90, 0], [0, 2], [90, 4], [180, 6]]) { m.sel = -1; m.arrow(a); compare(m.sel, i) }
	}
	function test_every_place_reached() {
		for (let n = 1; n <= 8; n++) {
			make(n)
			const seen = {}
			const queue = [-1]
			while (queue.length) {
				const at = queue.pop()
				for (const a of [-90, 0, 90, 180]) {
					m.sel = at; m.arrow(a)
					verify(m.sel >= 0 && m.sel < n)
					if (!seen[m.sel]) { seen[m.sel] = true; queue.push(m.sel) }
				}
			}
			compare(Object.keys(seen).length, n, n + " мест")
		}
	}
	function test_opposite_is_direct() { for (const n of [2, 4, 8]) { make(n); m.arrow(-90); m.arrow(90); compare(m.sel, n / 2) } }
	function test_no_columns_yet() { make(0); m.point(0, 50, 20); compare(m.sel, -1) }
	function test_arrow_stays_at_its_side() { make(5); m.arrow(-90); m.arrow(-90); compare(m.sel, 0) }
}
