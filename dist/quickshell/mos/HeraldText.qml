// Строка из частей разного цвета: [{t: текст, c: цвет, bg: фон}]. Текст
// чужой, поэтому только PlainText: разметка из уведомления не работает.
import QtQuick

Row {
	id: r
	property var segs: []
	Repeater {
		model: r.segs
		Rectangle {
			required property var modelData
			width: piece.width
			height: piece.height
			color: modelData.bg || "transparent"
			Text {
				id: piece
				textFormat: Text.PlainText
				font.family: "monospace"
				font.pointSize: Theme.fontPoint
				color: modelData.c
				text: modelData.t.replace(/ /g, "\u00a0") // подряд идущие пробелы не схлопываются
			}
		}
	}
}
