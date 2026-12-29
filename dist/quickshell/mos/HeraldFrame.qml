// Рамка herald: как окна утилит в терминале, но линиями, а не знаками
// (знаки рамки в Qt между строками не смыкаются). На верхней линии слева —
// заголовок, справа — пометка, на нижней — подсказки. Содержимое — внутри,
// сетка знаков моноширинного шрифта: cw — ширина знака, lh — высота строки.
import QtQuick

Rectangle {
	id: f

	property var head: []  // части строки: [{t, c, bg}]
	property var mark: []
	property var foot: []
	property int cols: 44
	default property alias content: inner.data

	readonly property real cw: metrics.advanceWidth
	readonly property real lh: Math.ceil(metrics.height)
	readonly property real bw: Math.max(1, Math.round(lh / 20))
	readonly property int innerCols: cols - 4

	color: Theme.bg
	width: Math.ceil(cols * cw)
	height: Math.ceil(inner.childrenRect.height + 2 * lh)

	TextMetrics {
		id: metrics
		font.family: "monospace"
		font.pointSize: Theme.fontPoint
		text: "M"
	}

	Rectangle {
		x: f.cw / 2
		y: Math.round(f.lh / 2)
		width: f.width - f.cw
		height: f.height - f.lh
		color: "transparent"
		border.color: Theme.line
		border.width: f.bw
	}

	component OnLine: Rectangle {
		property alias segs: s.segs
		visible: segs.length > 0
		width: s.width
		height: f.lh
		color: Theme.bg
		HeraldText { id: s }
	}
	OnLine { x: 2 * f.cw; segs: f.head }
	OnLine { x: f.width - 2 * f.cw - width; segs: f.mark }
	OnLine { x: 2 * f.cw; y: f.height - f.lh; segs: f.foot }

	Item {
		id: inner
		x: 2 * f.cw
		y: f.lh
		width: f.innerCols * f.cw
		height: childrenRect.height
	}
}
