// Правила круга кармана (PocketMenu.qml): места, куда ведут мышь и стрелки.
// Мест от одного до восьми, поровну по кругу: первое — сверху, дальше по
// часовой стрелке.
import QtQuick

QtObject {
	id: model

	property var columns: [] // имена столбцов
	property int sel: -1     // выбранный; -1 — никакой

	readonly property real step: 360 / Math.max(columns.length, 1)
	readonly property var angles: columns.map((_, i) => -90 + i * step) // градусы; 0 — вправо, 90 — вниз

	// turn — на сколько градусов повернуть от a к b, −180…180.
	function turn(a, b) { return ((b - a) % 360 + 540) % 360 - 180 }

	// nearest — место, ближайшее к направлению a.
	function nearest(a) {
		let best = -1, bd = 999
		angles.forEach((s, i) => {
			const d = Math.abs(turn(a, s))
			if (d < bd - 0.001) { best = i; bd = d }
		})
		return best
	}

	// point — мышь в (dx, dy) от середины; внутри inner ничего не выбрано.
	function point(dx, dy, inner) {
		if (columns.length === 0)
			return
		sel = Math.hypot(dx, dy) < inner ? -1 : nearest(Math.atan2(dy, dx) * 180 / Math.PI)
	}

	// arrow — стрелка в сторону a: первая ставит на ближайшее место, дальше —
	// шаг по кругу в эту сторону, а напротив — сразу; до любого места можно дойти.
	function arrow(a) {
		if (sel < 0) {
			sel = nearest(a)
			return
		}
		const d = turn(angles[sel], a)
		if (Math.abs(d) > 179.999) // напротив — прямо туда
			sel = nearest(a)
		else if (Math.abs(d) >= step / 2 + 0.001)
			sel = (sel + (d > 0 ? 1 : -1) + columns.length) % columns.length
	}
}
