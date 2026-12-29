// Строка меню из частей (internal/menuwin, seg): x — колонка, n — сколько
// колонок, t — текст, c и b — цвета, l — это знак рамки. Рамка рисуется
// линиями: знаки в Qt между строками не смыкаются.
import QtQuick

Item {
	id: row

	property var segs: []
	property real cw: 9
	property real lh: 20
	property real base: 16 // от верха строки до линии, на которой стоят буквы
	readonly property real bw: Math.max(1, Math.round(lh / 20)) // толщина линии

	Repeater {
		model: row.segs
		Rectangle {
			id: seg
			required property var modelData
			readonly property color ink: modelData.c || Theme.gray3
			readonly property bool frame: modelData.l === true
			x: Math.round(modelData.x * row.cw)
			width: Math.round((modelData.x + modelData.n) * row.cw) - x
			height: row.lh
			color: modelData.b || "transparent"

			Text {
				visible: !seg.frame
				y: row.base - baselineOffset // у запасного шрифта высота другая
				textFormat: Text.PlainText // текст чужой: разметка не работает
				font.family: "monospace"
				font.pointSize: Theme.fontPoint
				color: seg.ink
				text: seg.frame ? "" : seg.modelData.t.replace(/ /g, "\u00a0")
			}

			// Линия от середины клетки: влево, вправо, вверх, вниз.
			readonly property real cx: Math.round((width - row.bw) / 2)
			readonly property real cy: Math.round((row.lh - row.bw) / 2)
			function goes(signs) { return frame && signs.includes(modelData.t) }
			readonly property bool toLeft: goes("─┐┘┤┬┴┼")
			readonly property bool toRight: goes("─┌└├┬┴┼")
			readonly property bool toUp: goes("│└┘├┤┴┼")
			readonly property bool toDown: goes("│┌┐├┤┬┼")
			Rectangle {
				visible: seg.toLeft || seg.toRight
				x: seg.toLeft ? 0 : seg.cx
				width: (seg.toRight ? seg.width : seg.cx + row.bw) - x
				y: seg.cy
				height: row.bw
				color: seg.ink
			}
			Rectangle {
				visible: seg.toUp || seg.toDown
				y: seg.toUp ? 0 : seg.cy
				height: (seg.toDown ? seg.height : seg.cy + row.bw) - y
				x: seg.cx
				width: row.bw
				color: seg.ink
			}
		}
	}
}
