// Окно herald (win+n): история и настройки, в том же углу, что уведомления.
// Только вид и перевод клавиш, правила — в HeraldModel.qml:
//
//	┌─ notifications ─ settings ───────────────── × quiet ─┐
//	│ ◉ firefox wants to notify · 2 waiting                │
//	│     s sound   m silent   o off                       │
//	│ ○ screenspy   recording saved                  5 min │
//	└─ f open · x delete · m mute · … ─────────────────────┘
//
// У выбранной строки снизу раскрыт весь текст, поэтому строки разной высоты.
import QtQuick
import Quickshell
import Quickshell.Wayland

Scope {
	id: w

	required property var model
	required property var focusedScreen // какой экран сейчас в фокусе: функция
	property real now: Date.now()
	property bool lit: true
	property bool helping: false // зажата h

	property var screen: null
	Connections {
		target: w.model
		function onOpenChanged() {
			w.helping = false
			w.now = Date.now()
			w.screen = w.focusedScreen()
		}
		function onHistoryChanged() { w.now = Date.now() }
	}
	Timer {
		interval: 10000
		repeat: true
		running: w.model.open
		onTriggered: w.now = Date.now()
	}
	Timer {
		interval: Theme.alertHalf
		repeat: true
		running: w.model.open && w.model.rows.some(r => r.kind === "ask" || r.perm === "ask")
		onTriggered: w.lit = !w.lit
	}

	// Буква — по самой букве, а на нелатинской раскладке — по месту клавиши
	// (коды evdev + 8), как в других утилитах.
	readonly property var places: ({ 26: "e", 32: "o", 39: "s", 41: "f", 43: "h", 53: "x", 58: "m" })
	readonly property var named: ({
		[Qt.Key_Up]: "up", [Qt.Key_Down]: "down", [Qt.Key_Left]: "left", [Qt.Key_Right]: "right",
		[Qt.Key_Return]: "enter", [Qt.Key_Enter]: "enter", [Qt.Key_Escape]: "esc",
		[Qt.Key_Backspace]: "backspace"
	})
	function keyOf(e) {
		if (named[e.key])
			return named[e.key]
		if (e.modifiers & (Qt.ControlModifier | Qt.AltModifier | Qt.MetaModifier))
			return ""
		if (e.key >= Qt.Key_A && e.key <= Qt.Key_Z)
			return String.fromCharCode(e.key).toLowerCase()
		return places[e.nativeScanCode] || ""
	}

	readonly property var permLook: ({
		sound: { g: Theme.glyphActive, c: Theme.active, t: "sound" },
		errors: { g: Theme.glyphActive, c: Theme.active, t: "sound on errors" },
		silent: { g: Theme.glyphInactive, c: Theme.inactive, t: "silent" },
		off: { g: Theme.glyphOff, c: Theme.off, t: "off" },
		ask: { g: Theme.glyphBusy, c: Theme.alert, t: "no answer yet" }
	})

	// line — строка r шириной n знаков: части с цветом.
	function line(r, on, n) {
		const m = model
		const look = r.kind === "app" ? permLook[r.perm] : null
		let glyph = Theme.glyphInactive, gc = Theme.inactive, left = "", right = ""
		if (r.kind === "ask") {
			glyph = Theme.glyphBusy
			gc = lit ? Theme.alert : Theme.gray0
			left = m.cut(r.app, 24) + " wants to notify"
			right = r.waiting > 0 ? r.waiting + " waiting" : ""
		} else if (r.kind === "note") {
			if (r.urgent) {
				glyph = Theme.glyphError
				gc = Theme.error
			}
			left = m.pad(m.cut(r.app, 12), 13) + (r.title || r.body)
			right = (r.count > 1 ? "×" + r.count + "  " : "") + m.ago(r.time, now)
		} else if (r.kind === "show") {
			glyph = " "
			left = "show for"
			right = m.durationLabel(m.showFor)
		} else {
			glyph = look.g
			gc = r.perm === "ask" && !lit ? Theme.gray0 : look.c
			left = r.app
			right = look.t
		}
		const chip = on && m.asking ? " delete? " : ""
		const room = n - 4 - right.length - 1 - chip.length
		left = m.pad(m.cut(left, room), room)
		if (!on) {
			// Требует внимания — пока горит, ярче и фон строки.
			const back = r.kind === "ask" || r.perm === "ask" ? (lit ? Theme.alertStrong : Theme.alertTint) : undefined
			return [{ t: "  ", c: Theme.gray1, bg: back }, { t: glyph, c: gc, bg: back }, { t: " " + left, c: Theme.gray3, bg: back }, { t: " " + right, c: look ? gc : Theme.gray1, bg: back }]
		}
		// Уведомления — список, в нём инверсия; настройка — тихий фон, а
		// инверсия — когда из неё раскрыт список: тогда курсор › уже в нём.
		const open = m.menu !== null
		const inverse = open || m.tab === 0
		const bg = inverse ? Theme.gray3 : Theme.inactiveTint, fg = inverse ? Theme.bg : Theme.gray3
		const plain = inverse && (r.kind === "note" && !r.urgent || r.perm === "silent")
		const out = [{ t: open ? "  " : "› ", c: fg, bg: bg }, { t: glyph, c: plain ? fg : gc, bg: bg }, { t: " " + left, c: fg, bg: bg }]
		if (chip)
			out.push({ t: chip, c: Theme.gray3, bg: Theme.inactiveBgOn })
		return out.concat([{ t: " " + right, c: fg, bg: bg }])
	}

	// choices — варианты ответа в строку: буква, название. Enter открывает их списком.
	function choices(app) {
		const out = [{ t: "    ", c: Theme.gray1 }]
		model.permChoices(app).forEach(p => {
			const key = Object.keys(model.permLetters).find(k => model.permLetters[k] === p)
			out.push({ t: " " + key, c: Theme.gray1 }, { t: " " + p + "   ", c: Theme.gray3 })
		})
		return out
	}

	LazyLoader {
		active: w.model.open

		PanelWindow {
			id: win
			screen: w.screen
			color: "transparent"
			anchors { top: true; right: true }
			exclusiveZone: 0
			// В упор к строке sway; идёт запись — под её знаком.
			margins { top: w.model.recording ? frame.lh : 0; right: Math.round(frame.lh / 2) }
			implicitWidth: frame.width
			implicitHeight: frame.height
			WlrLayershell.layer: WlrLayer.Overlay
			// Сочетания sway работают: win+n закрывает окно.
			WlrLayershell.keyboardFocus: WlrKeyboardFocus.Exclusive
			WlrLayershell.namespace: "mos-herald-window"

			HeraldFrame {
				id: frame
				readonly property real screenW: win.screen ? win.screen.width : 1920
				readonly property real screenH: win.screen ? win.screen.height : 1080
				cols: Math.max(24, Math.min(84, Math.floor(screenW / cw) - 3))

				readonly property var hints: w.model.hints()
				readonly property bool fits: hints.reduce((n, h) => n + h[0].length + h[1].length + 4, 0) <= cols - 4
				readonly property bool help: w.helping && !fits

				head: {
					const tab = (name, on) => ({ t: " " + name + " ", c: on ? Theme.bg : Theme.gray1, bg: on ? Theme.gray3 : Theme.bg })
					return [tab("notifications", w.model.tab === 0), { t: " ", c: Theme.line }, tab("settings", w.model.tab === 1)]
				}
				mark: w.model.hushed ? [{ t: " " + Theme.glyphOff + " quiet" + (w.model.recording ? " · rec" : "") + " ", c: Theme.off }] : []
				foot: {
					if (!fits)
						return [{ t: " h", c: Theme.gray2 }, { t: " help ", c: Theme.gray1 }]
					const out = [{ t: " ", c: Theme.gray1 }]
					hints.forEach((h, i) => {
						if (i > 0)
							out.push({ t: " · ", c: Theme.gray0 })
						out.push({ t: h[0], c: Theme.gray2 }, { t: " " + h[1], c: Theme.gray1 })
					})
					return out.concat([{ t: " ", c: Theme.gray1 }])
				}

				Item {
					width: frame.innerCols * frame.cw
					height: Math.max(frame.help ? grid.height : w.model.rows.length === 0 ? frame.lh : list.height, frame.lh)

					Column {
						id: grid
						visible: frame.help
						Repeater {
							model: frame.hints
							HeraldText {
								required property var modelData
								segs: [{ t: w.model.pad(modelData[0], 9), c: Theme.gray3 }, { t: modelData[1], c: Theme.gray1 }]
							}
						}
					}

					HeraldText {
						visible: !frame.help && w.model.rows.length === 0
						segs: [{ t: "  no notifications", c: Theme.gray1 }]
					}

					ListView {
						id: list
						visible: !frame.help
						width: parent.width
						// Не выше двух третей экрана, дальше — листается за выбранной строкой.
						height: Math.min(contentHeight, Math.floor(frame.screenH * 0.66 / frame.lh) * frame.lh)
						clip: true
						interactive: false
						boundsBehavior: Flickable.StopAtBounds
						model: ScriptModel { values: w.model.rows; objectProp: "id" }
						currentIndex: w.model.sel
						highlightMoveDuration: 0
						highlightFollowsCurrentItem: true

						delegate: Column {
							id: item
							required property var modelData
							required property int index
							readonly property bool on: index === w.model.sel
							width: list.width

							HeraldText { segs: w.line(item.modelData, item.on, frame.innerCols) }

							HeraldText {
								visible: item.on && item.modelData.kind === "ask" && !w.model.menu
								segs: visible ? w.choices(item.modelData.app) : []
							}

							// Весь текст выбранного уведомления.
							Text {
								visible: item.on && item.modelData.kind === "note" && text !== ""
								x: 4 * frame.cw
								width: (frame.innerCols - 5) * frame.cw
								textFormat: Text.PlainText
								font.family: "monospace"
								font.pointSize: Theme.fontPoint
								color: Theme.gray2
								wrapMode: Text.Wrap
								maximumLineCount: 12
								elide: Text.ElideRight
								readonly property var n: item.modelData
								text: n.kind !== "note" ? "" : n.title.length > frame.innerCols - 27 && n.body !== "" ? n.title + "\n" + n.body : n.body || (n.title.length > frame.innerCols - 27 ? n.title : "")
							}

							Repeater { // выбор под строкой настройки
								model: item.on && w.model.menu ? w.model.menu.items : []
								HeraldText {
									required property var modelData
									required property int index
									readonly property bool cur: w.model.menu !== null && index === w.model.menu.sel
									readonly property bool set: w.model.menu !== null && index === w.model.menu.now // стоит сейчас
									readonly property string key: modelData.key ? modelData.key + " " : ""
									readonly property var bg: cur ? Theme.inactiveTint : undefined
									segs: [
										{ t: cur ? "    › " : "      ", c: Theme.gray3, bg: bg },
										{ t: key, c: cur ? Theme.gray3 : Theme.gray1, bg: bg },
										{ t: (set ? Theme.glyphActive : Theme.glyphInactive) + " ", c: set ? Theme.active : Theme.inactive, bg: bg },
										{ t: w.model.pad(modelData.label, frame.innerCols - 8 - key.length), c: cur ? Theme.gray3 : Theme.gray2, bg: bg }
									]
								}
							}
						}
					}
				}

				focus: true
				Keys.onPressed: e => {
					const k = w.keyOf(e)
					e.accepted = true
					if ([Qt.Key_Shift, Qt.Key_Control, Qt.Key_Alt, Qt.Key_Meta, Qt.Key_Super_L, Qt.Key_Super_R, Qt.Key_AltGr, Qt.Key_CapsLock].includes(e.key))
						return // сами по себе ничего не значат
					if (k === "h" && !w.model.asking)
						w.helping = true
					else // незнакомая клавиша — тоже: она снимает вопрос
						w.model.key(k, !!(e.modifiers & Qt.ShiftModifier))
				}
				Keys.onReleased: e => {
					if (!e.isAutoRepeat && w.keyOf(e) === "h")
						w.helping = false
				}
			}
		}
	}
}
