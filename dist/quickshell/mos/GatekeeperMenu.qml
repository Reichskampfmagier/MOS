// Вид окна gatekeeper — как меню охраны (GuardMenu.qml), сверху — о чём просят:
//
//	┌─ gatekeeper ───────────────────────────────────────────────────────────┐
//	│  Authentication is needed to run `/usr/bin/gparted' as the super user  │
//	│  org.freedesktop.policykit.exec                                        │
//	├────────────────────────────────────────┬──────┬──────────┬──────────┤
//	│  password  ******▏                     │  US  │  ○ caps  │  left 2  │
//	└─ enter allow · win+space layout · esc refuse ─┴──────┴──────────┴──────────┘
//
// Просят пароль другого пользователя — «password of root». Почему пароль не
// приняли не по его вине (вход заблокирован) — строками над полем.
import QtQuick

Rectangle {
	id: g

	required property var model      // GatekeeperModel
	property string layout: ""       // раскладка, коротко: US, RU
	property bool layoutOk: true     // первая: пароли обычно латиницей
	property real now: 0             // мс: мигание
	property real room: 1e6          // сколько места по ширине

	readonly property real cw: metrics.advanceWidth
	readonly property real lh: metrics.height
	readonly property real pad: Math.round(lh * 0.4)
	readonly property real bw: Math.max(1, Math.round(lh / 20))
	readonly property int cols: Math.max(40, Math.min(76, Math.floor(room / cw) - 2))

	TextMetrics {
		id: metrics
		font.family: "monospace"
		font.pointSize: Theme.fontPoint
		text: "M"
	}

	color: Theme.bg
	width: cols * cw
	height: about.y + about.height + pad + bw + 2 * pad + 1.5 * lh

	function seg(t, c) { return { t: t, c: c } }

	readonly property string label: model.request && model.request.user ? "password of " + model.request.user : "password"
	readonly property bool caretOn: (now - model.picked) % Theme.blinkPeriod >= Theme.blinkOff
	readonly property var field: {
		const m = model
		if (m.phase === "checking")
			return [seg(Theme.glyphProgress + " checking", Math.floor(now / Theme.progressHalf) % 2 === 0 ? Theme.progress : Theme.gray0)]
		if (m.phase === "denied")
			return [seg(Theme.glyphError + " wrong password · refused", Theme.error)]
		if (m.typed === "" && m.phase === "wrong")
			return [seg(Theme.glyphError + " wrong password", Theme.error)]
		if (m.typed === "" && m.phase === "again")
			return [seg(Theme.glyphError + " password not accepted", Theme.error)]
		// Больше, чем влезает, не показываем, чтобы не наехать на ячейки.
		const stars = Math.max(1, Math.floor((statusX - field0.x) / cw) - label.length - 4)
		return [seg(Theme.glyphSecret.repeat(Math.min(m.typed.length, stars)), Theme.gray3), seg(caretOn ? Theme.glyphCaret : " ", Theme.gray3)]
	}

	// Ячейки справа.
	readonly property var status: [
		layoutOk ? seg(layout || "—", Theme.gray2) : seg(Theme.glyphCheck + " " + layout, Theme.progress),
		model.caps ? seg(Theme.glyphCheck + " CAPS", Theme.progress) : seg(Theme.glyphInactive + " caps", Theme.gray1),
		seg("left " + model.left, model.left < 2 ? Theme.error : Theme.gray2)
	]
	readonly property int cellPad: cols < 60 ? 1 : 2
	function cellsBefore(i) { return status.slice(0, i).reduce((n, s) => n + s.t.length + 2 * cellPad, 0) }
	readonly property real statusX: width - cw / 2 - cellsBefore(status.length) * cw

	readonly property var hints: {
		if (!model.typing)
			return []
		const all = [["enter", "allow"], ["win+space", "layout"], ["esc", "refuse"]]
		return cols < 60 ? [all[0], all[2]] : all
	}

	component Segs: Row {
		id: segRow
		property var segs: []
		Repeater {
			model: segRow.segs
			Text {
				required property var modelData
				text: modelData.t
				color: modelData.c
				textFormat: Text.PlainText
				font.family: "monospace"
				font.pointSize: Theme.fontPoint
			}
		}
	}

	// Надпись на линии рамки: фон под ней прерывает линию.
	component OnLine: Rectangle {
		property alias segs: inner.segs
		width: inner.width
		height: g.lh
		color: Theme.bg
		Segs { id: inner }
	}

	// Чужой текст: переносится, разметка в нём не работает.
	component Say: Text {
		width: about.width
		wrapMode: Text.WrapAtWordBoundaryOrAnywhere
		maximumLineCount: 6
		elide: Text.ElideRight
		textFormat: Text.PlainText
		font.family: "monospace"
		font.pointSize: Theme.fontPoint
		visible: text !== ""
	}

	Rectangle {
		id: frame
		x: g.cw / 2
		y: g.lh / 2
		width: g.width - g.cw
		height: g.height - g.lh
		color: "transparent"
		border.color: Theme.line
		border.width: g.bw
	}

	Column {
		id: about
		x: 2 * g.cw
		y: g.lh + g.pad
		width: g.width - 4 * g.cw
		Say {
			text: g.model.request ? g.model.request.message : ""
			color: Theme.gray3
		}
		Say {
			text: g.model.request ? g.model.request.action : ""
			color: Theme.gray1
		}
		Repeater {
			model: g.model.notes
			Say {
				required property string modelData
				text: modelData
				color: Theme.error
			}
		}
	}

	// Линия над полем.
	Rectangle {
		id: line
		x: frame.x
		y: about.y + about.height + g.pad
		width: frame.width
		height: g.bw
		color: Theme.line
	}

	Repeater {
		model: g.status.length
		Rectangle {
			required property int index
			x: g.statusX + g.cellsBefore(index) * g.cw
			y: line.y
			width: g.bw
			height: frame.y + frame.height - y
			color: Theme.line
		}
	}

	Segs {
		id: field0
		x: 2 * g.cw
		y: line.y + g.pad
		segs: [g.seg(g.label + "  ", Theme.gray1)].concat(g.field)
	}
	Repeater {
		model: g.status
		Segs {
			required property var modelData
			required property int index
			x: g.statusX + (g.cellsBefore(index) + g.cellPad) * g.cw
			y: field0.y
			segs: [modelData]
		}
	}

	OnLine {
		x: 2 * g.cw
		y: 0
		segs: [g.seg(" gatekeeper ", Theme.gray2)]
	}
	OnLine {
		visible: g.hints.length > 0
		x: 2 * g.cw
		y: g.height - g.lh
		segs: {
			const out = [g.seg(" ", Theme.line)]
			g.hints.forEach((h, i) => {
				if (i > 0)
					out.push(g.seg(" · ", Theme.gray0))
				out.push(g.seg(h[0], Theme.gray2), g.seg(" " + h[1], Theme.gray1))
			})
			return out.concat([g.seg(" ", Theme.line)])
		}
	}
}
