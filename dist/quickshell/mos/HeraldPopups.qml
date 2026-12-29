// Всплывающие уведомления herald: справа вверху на мониторе в фокусе, в упор
// к строке sway. Мышью на них ничего не нажать: они от неё прячутся.
//
// Где указатель, Wayland говорит только окну под ним. Поэтому:
//   - окно уведомлений шире их самих на near — вошёл указатель, значит он
//     рядом: уведомления исчезают (dodging), вместе с окном, и мышь
//     работает с тем, что под ними;
//   - вернуть их пора, когда указатель вышел из этого места. Пока они
//     спрятаны, все экраны, кроме этого места, накрыты прозрачными окнами:
//     первое, которое почувствовало указатель, и говорит, что он ушёл, — и
//     окна сразу исчезают. Ни памяти, ни мыши они в остальное время не берут.
//
// Указатель мог стоять в углу заранее: окно сначала прозрачное (probing), и
// если за это время указатель нашёлся в нём — уведомления идут влево. О
// неподвижном указателе sway новому окну не сообщает, поэтому его просят
// посмотреть ещё раз: сдвинуть указатель на ноль точек.
import QtQuick
import Quickshell
import Quickshell.I3
import Quickshell.Wayland

Scope {
	id: pop

	required property var model
	required property var focusedScreen // какой экран сейчас в фокусе: функция
	readonly property int near: 40
	readonly property int probeMs: 120

	property var screen: null
	property bool atLeft: false
	property bool probing: false
	property bool lit: true
	readonly property bool any: model.popups.length > 0
	property real zoneW: 0 // место уведомлений вместе с near
	property real zoneH: 0

	onAnyChanged: any ? place() : model.dodging = false

	// Новое уведомление — туда, где сейчас работают, и остальные вместе с
	// ним: висящая ошибка не держит их на другом мониторе.
	Connections {
		target: pop.model
		function onArrived() {
			if (pop.any && pop.screen !== pop.focusedScreen())
				pop.place()
		}
	}
	Connections {
		target: Quickshell
		function onScreensChanged() { // монитор отключили
			if (pop.any && !Quickshell.screens.includes(pop.screen))
				pop.place()
		}
	}

	function place() {
		screen = focusedScreen()
		model.dodging = false
		atLeft = false
		probing = true
		probe.restart()
	}

	Timer {
		id: probe
		interval: pop.probeMs
		onTriggered: pop.probing = false
	}

	Timer {
		interval: pop.probeMs / 2 // окно к этому времени уже на экране
		running: pop.probing
		onTriggered: I3.dispatch("seat - cursor move 0 0")
	}

	function entered() {
		if (probing) {
			probe.stop()
			probing = false
			atLeft = true
		} else {
			model.dodging = true
		}
	}

	Timer { // вопрос о разрешении требует внимания — мигает
		interval: Theme.alertHalf
		repeat: true
		running: pop.any && !pop.model.dodging && pop.model.shown.some(p => p.kind === "ask")
		onTriggered: pop.lit = !pop.lit
	}

	LazyLoader {
		active: pop.any && !pop.model.dodging

		PanelWindow {
			id: win
			screen: pop.screen
			color: "transparent"
			anchors { top: true; right: !pop.atLeft; left: pop.atLeft }
			exclusiveZone: 0 // под строкой sway, а места у окон не отнимает
			implicitWidth: col.width + pop.near + col.edge
			implicitHeight: col.y + col.height + pop.near
			WlrLayershell.layer: WlrLayer.Overlay
			WlrLayershell.keyboardFocus: WlrKeyboardFocus.None
			WlrLayershell.namespace: "mos-herald"

			onWidthChanged: pop.zoneW = width
			onHeightChanged: pop.zoneH = height

			MouseArea {
				anchors.fill: parent
				hoverEnabled: true
				acceptedButtons: Qt.NoButton
				onEntered: pop.entered()
				onPositionChanged: pop.entered()
			}

			Column {
				id: col
				readonly property real edge: Math.round(probeText.height / 2)
				x: pop.atLeft ? edge : pop.near
				y: pop.model.recording ? probeText.height : 0 // в упор к строке sway; идёт запись — под её знаком
				visible: !pop.probing
				spacing: 0

				Repeater {
					model: pop.model.shown
					HeraldFrame {
						id: card
						required property var modelData
						readonly property var p: modelData
						readonly property string asks: " wants to notify · win+n"
						readonly property string askApp: pop.model.cut(p.app, innerCols - 2 - asks.length)
						readonly property color askBg: pop.lit ? Theme.alertStrong : Theme.alertTint
						// Узкий экран — уже и рамка.
						cols: Math.min(46, Math.floor((win.screen ? win.screen.width : 1920) / cw) - 6)
						head: [{ t: " " + (p.kind === "note" ? p.app : "herald") + " ", c: Theme.gray2 }]
						mark: p.kind === "note" && p.count > 1 ? [{ t: " ×" + p.count + " ", c: Theme.gray2 }] : []

						Column {
							HeraldText {
								visible: card.p.kind !== "note"
								segs: card.p.kind === "ask"
									? [{ t: Theme.glyphBusy + " ", c: pop.lit ? Theme.alert : Theme.gray0, bg: card.askBg }, { t: card.askApp, c: Theme.gray3, bg: card.askBg }, { t: pop.model.pad(card.asks, card.innerCols - 2 - card.askApp.length), c: Theme.gray2, bg: card.askBg }]
									: [{ t: card.p.count + (card.p.count === 1 ? " notification" : " notifications"), c: Theme.gray3 }, { t: " · win+n", c: Theme.gray2 }]
							}
							Row {
								visible: card.p.kind === "note"
								Text {
									visible: card.p.urgent
									text: Theme.glyphError + " "
									color: Theme.error
									font: line.font
								}
								Text {
									id: line
									width: (card.innerCols - (card.p.urgent ? 2 : 0)) * card.cw
									textFormat: Text.PlainText
									font.family: "monospace"
									font.pointSize: Theme.fontPoint
									color: card.p.urgent ? Theme.error : Theme.gray3
									text: card.p.title || card.p.body
									wrapMode: Text.Wrap
									maximumLineCount: 2
									elide: Text.ElideRight
								}
							}
							Text {
								visible: card.p.kind === "note" && card.p.title !== "" && card.p.body !== ""
								width: card.innerCols * card.cw
								textFormat: Text.PlainText
								font: line.font
								color: Theme.gray2
								text: card.p.body
								wrapMode: Text.Wrap
								maximumLineCount: 3
								elide: Text.ElideRight
							}
						}
					}
				}

				Rectangle {
					visible: pop.model.more > 0
					anchors.right: parent.right
					width: moreText.width
					height: moreText.height
					color: Theme.bg
					HeraldText { id: moreText; segs: [{ t: " +" + pop.model.more, c: Theme.gray3 }, { t: " · win+n ", c: Theme.gray2 }] }
				}
			}

			Text { // высота строки
				id: probeText
				visible: false
				text: "M"
				font.family: "monospace"
				font.pointSize: Theme.fontPoint
			}
		}
	}

	Variants {
		model: pop.any && pop.model.dodging ? Quickshell.screens : []

		PanelWindow {
			id: catcher
			required property var modelData
			readonly property bool here: modelData === pop.screen
			screen: modelData
			color: "transparent"
			anchors { top: true; bottom: true; left: true; right: true }
			exclusionMode: ExclusionMode.Ignore
			WlrLayershell.layer: WlrLayer.Overlay
			WlrLayershell.keyboardFocus: WlrKeyboardFocus.None
			WlrLayershell.namespace: "mos-herald-away"

			// Место уведомлений — дыра: там мышь работает как обычно. Сверху —
			// с запасом на строку sway, под которой они стоят.
			mask: Region {
				width: catcher.width
				height: catcher.height
				Region {
					intersection: Intersection.Subtract
					x: pop.atLeft ? 0 : catcher.width - pop.zoneW
					width: catcher.here ? pop.zoneW : 0
					height: catcher.here ? pop.zoneH + pop.near : 0
				}
			}

			MouseArea {
				anchors.fill: parent
				hoverEnabled: true
				onEntered: pop.model.dodging = false
				onPositionChanged: pop.model.dodging = false
				onPressed: pop.model.dodging = false
			}
		}
	}
}
