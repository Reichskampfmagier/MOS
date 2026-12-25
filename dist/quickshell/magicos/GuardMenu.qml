// Меню авторизации neugier-guard — только вид, логика в NeugierGuard.qml.
// Три строки в рамке, сетка знаков моноширинного шрифта, как окна утилит
// в терминале:
//
//	┌─ neugier-guard ━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━──────── ◌ 24 s ─┐
//	│  password  ******▏                          │  US  │  ○ caps  │  left 2  │
//	└─ enter unlock · win+space layout · esc clear ─┴──────┴──────────┴──────────┘
//
//   - Верхняя линия рамки — отсчёт: выгорает справа налево, мигает (идёт
//     процесс), в последние 10 секунд — чаще. Справа на ней — сколько
//     осталось. Срока нет (охрана ждёт пароль сколько нужно) — линия серая.
//   - Поле пароля — звёздочка на каждый знак.
//   - Справа — ячейки: раскладка (не первая — оранжевый ▲), Caps Lock
//     (включён — оранжевый ▲), сколько попыток осталось (после неверной —
//     коралловым).
//   - Состояния вместо поля: ◌ checking, ! wrong password, ● away … (снята,
//     линия зелёная), ! time out · logging out, ! и причина, почему пароль
//     нужен ещё раз (logout failed).
//
// Линии рамки — линиями, а не знаками: знаки рамки в Qt не смыкаются между
// строками, как в терминале.
import QtQuick

Rectangle {
	id: m

	property var guard: null // охрана (NeugierGuard.qml): меню грузится отдельно от неё

	readonly property bool timed: guard ? guard.timed : false // срок идёт
	readonly property real fraction: guard ? guard.left / (guard.authFor * 1000) : 1 // сколько времени осталось, доля
	readonly property int secondsLeft: guard ? Math.ceil(guard.left / 1000) : 0
	readonly property string phase: guard ? guard.phase : "" // "", checking, wrong, again, passed, timeout, denied
	readonly property string reason: guard ? guard.reason : "" // для again
	readonly property int count: guard ? guard.typed.length : 0 // сколько знаков набрано
	readonly property string layout: guard ? guard.layoutShort(guard.layoutName) : "" // раскладка, коротко: US, RU
	readonly property bool layoutOk: guard ? guard.layoutIndex === 0 : true
	readonly property bool caps: guard ? guard.caps : false
	readonly property int triesLeft: guard ? guard.triesLeft : 2
	readonly property int tries: guard ? guard.tries : 2
	readonly property int away: guard ? Math.round((now - guard.armedAt) / 60000) : 0 // минут не было за ПК (для passed)
	readonly property real now: guard ? guard.now : 0 // мс: мигание
	readonly property real picked: guard ? guard.picked : 0 // мс: когда открыли (место ввода сразу гаснет)

	readonly property int cols: 76
	readonly property int maxStars: 32 // больше — не показываем, чтобы не наехать на ячейки

	readonly property real cw: metrics.advanceWidth // ширина знака
	readonly property real lh: metrics.height       // высота строки
	readonly property real pad: Math.round(lh * 0.4) // воздух над и под строкой поля
	readonly property real bw: Math.max(1, Math.round(lh / 20)) // толщина линий

	TextMetrics {
		id: metrics
		font.family: "monospace"
		font.pointSize: Theme.fontPoint
		text: "M"
	}

	color: Theme.bg
	width: cols * cw
	height: 3 * lh + 2 * pad

	// --- Что показать. ---

	readonly property bool typing: phase === "" || phase === "wrong" || phase === "again"
	readonly property bool over: phase === "timeout" || phase === "denied"

	// Место ввода коротко гаснет раз в секунду и сразу при открытии.
	readonly property bool caretOn: (now - picked) % Theme.blinkPeriod >= Theme.blinkOff

	// Линия отсчёта: идёт — мигает (в последние 10 секунд чаще), снята —
	// зелёная ровно, всё — пусто.
	readonly property color lineColor: phase === "passed" ? Theme.active : Theme.progress
	readonly property bool lineOn: {
		if (phase === "passed")
			return true
		const half = secondsLeft <= 10 ? Theme.alertHalf : Theme.progressHalf
		return Math.floor(now / half) % 2 === 0
	}

	readonly property var timer: {
		if (phase === "passed")
			return seg(Theme.glyphActive + " disarmed", Theme.active)
		if (over)
			return seg(Theme.glyphError + " 0 s", Theme.error)
		if (!timed)
			return seg("no limit", Theme.gray1)
		return seg(Theme.glyphProgress + " " + secondsLeft + " s", Theme.progress)
	}

	function seg(t, c) { return { t: t, c: c } }

	// field — поле или состояние вместо него.
	readonly property var field: {
		switch (phase) {
		case "checking":
			return [seg(Theme.glyphProgress + " checking", Theme.progress)]
		case "passed":
			return [seg(Theme.glyphActive + " away " + Math.max(away, 1) + " min", Theme.active)]
		case "timeout":
			return [seg(Theme.glyphError + " time out · logging out", Theme.error)]
		case "denied":
			return [seg(Theme.glyphError + " wrong password · logging out", Theme.error)]
		case "wrong":
			if (count === 0)
				return [seg(Theme.glyphError + " wrong password", Theme.error)]
			break
		case "again":
			if (count === 0)
				return [seg(Theme.glyphError + " " + reason, Theme.error)]
		}
		return [seg(Theme.glyphSecret.repeat(Math.min(count, maxStars)), Theme.gray3), seg(caretOn ? Theme.glyphCaret : " ", Theme.gray3)]
	}

	// Ячейки справа: текст и цвет.
	readonly property var status: [
		layoutOk ? seg(layout || "—", Theme.gray2) : seg(Theme.glyphCheck + " " + layout, Theme.progress),
		caps ? seg(Theme.glyphCheck + " CAPS", Theme.progress) : seg(Theme.glyphInactive + " caps", Theme.gray1),
		seg("left " + triesLeft, triesLeft < tries ? Theme.error : Theme.gray2)
	]
	readonly property int cellPad: 2 // знаков по бокам ячейки
	function cellsBefore(i) { return status.slice(0, i).reduce((n, s) => n + s.t.length + 2 * cellPad, 0) }
	readonly property real statusX: width - cw / 2 - cellsBefore(status.length) * cw

	readonly property var hints: typing ? [["enter", "unlock"], ["win+space", "layout"], ["esc", "clear"]] : []

	// --- Рамка. ---

	Rectangle {
		id: frame
		x: m.cw / 2
		y: m.lh / 2
		width: m.width - m.cw
		height: m.height - m.lh
		color: "transparent"
		border.color: Theme.line
		border.width: m.bw
	}

	// Отсчёт — поверх верхней линии, слева, длиной по оставшемуся.
	Rectangle {
		x: frame.x
		y: frame.y
		width: frame.width * Math.min(Math.max(m.over ? 0 : m.fraction, 0), 1)
		height: m.bw
		color: m.lineColor
		visible: m.lineOn && (m.timed || m.phase === "passed")
	}

	// Вертикальные линии между полем и ячейками справа.
	Repeater {
		model: m.status.length
		Rectangle {
			required property int index
			x: m.statusX + m.cellsBefore(index) * m.cw
			y: frame.y
			width: m.bw
			height: frame.height
			color: Theme.line
		}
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
				font.family: "monospace"
				font.pointSize: Theme.fontPoint
			}
		}
	}

	// Надпись на линии рамки: фон под ней прерывает линию.
	component OnLine: Rectangle {
		property alias segs: inner.segs
		width: inner.width
		height: m.lh
		color: Theme.bg
		Segs { id: inner }
	}

	OnLine {
		x: 2 * m.cw
		y: 0
		segs: [m.seg(" neugier-guard ", Theme.gray2)]
	}

	OnLine {
		x: m.width - 2 * m.cw - width
		y: 0
		segs: [m.seg(" ", Theme.line), m.timer, m.seg(" ", Theme.line)]
	}

	// Строка поля.
	Segs {
		x: 2 * m.cw
		y: m.lh + m.pad
		segs: [m.seg("password  ", Theme.gray1)].concat(m.field)
	}

	Repeater {
		model: m.status
		Segs {
			required property var modelData
			required property int index
			x: m.statusX + (m.cellsBefore(index) + m.cellPad) * m.cw
			y: m.lh + m.pad
			segs: [modelData]
		}
	}

	// Подсказки клавиш — в нижней линии слева.
	OnLine {
		visible: m.hints.length > 0
		x: 2 * m.cw
		y: m.height - m.lh
		segs: {
			let out = [m.seg(" ", Theme.line)]
			m.hints.forEach((h, i) => {
				if (i > 0)
					out.push(m.seg(" · ", Theme.gray0))
				out.push(m.seg(h[0], Theme.gray2), m.seg(" " + h[1], Theme.gray1))
			})
			return out.concat([m.seg(" ", Theme.line)])
		}
	}
}
