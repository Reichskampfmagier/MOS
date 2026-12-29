// gatekeeper: окно пароля, когда программе нужны права администратора.
// Запросы принимает и пароль проверяет агент polkit — программа
// /usr/lib/mos/gatekeeper (cmd/gatekeeper), она работает, пока жив
// графический слой. Правила — GatekeeperModel.qml, вид — GatekeeperMenu.qml.
//
// Окно забирает ввод сразу, как появилось (решение автора): лишнее в поле
// видно, а пауза мешала бы быстро набрать пароль.
import QtQuick
import Quickshell
import Quickshell.Io
import Quickshell.I3
import Quickshell.Wayland

Scope {
	id: gate

	required property var focusedScreen // какой монитор сейчас в фокусе: функция
	property alias held: rules.held     // охрана или перерыв: запрос ждёт
	readonly property alias open: rules.open

	property var screen: null
	property real now: Date.now()

	onOpenChanged: {
		if (open) {
			now = Date.now()
			screen = focusedScreen()
			layoutBefore = -1
			layoutProc.running = true
		} else if (layoutBefore > 0) {
			setLayout(layoutBefore)
			layoutBefore = -1
		}
	}

	GatekeeperModel {
		id: rules
		onSend: message => agent.write(JSON.stringify(message) + "\n")
	}

	Process {
		id: agent
		command: [Quickshell.env("MOS_GATEKEEPER") || "/usr/lib/mos/gatekeeper"]
		running: true
		stdinEnabled: true
		stdout: SplitParser { onRead: line => rules.read(JSON.parse(line)) }
		stderr: SplitParser { onRead: line => console.warn(line) }
		// Кончился: polkit перезапустили или вышла ошибка. Программам, что ждали, polkit отказал сам.
		onRunningChanged: {
			if (running)
				return
			rules.clear()
			again.restart()
		}
	}
	Timer {
		id: again
		interval: 3000
		onTriggered: agent.running = true
	}

	Timer {
		interval: 100
		repeat: true
		running: gate.open
		onTriggered: gate.now = Date.now()
	}

	// Монитор с окном отключили.
	Connections {
		target: Quickshell
		function onScreensChanged() {
			if (gate.open && !Quickshell.screens.includes(gate.screen))
				gate.screen = gate.focusedScreen()
		}
	}

	// --- Раскладка: окно открывается на первой, как меню охраны, а потом
	// возвращается прежняя. Win+Space работает как всегда — через sway. ---

	property string layoutName: ""
	property int layoutIndex: 0
	property int layoutBefore: -1 // -1 — ещё не узнали

	function setLayout(i) { I3.dispatch("input type:keyboard xkb_switch_layout " + i) }

	function layoutRead(text) {
		let kb = null
		try {
			kb = JSON.parse(text).find(i => i.type === "keyboard" && (i.xkb_layout_names || []).length > 0)
		} catch (e) {
		}
		if (!kb || !open)
			return
		layoutIndex = kb.xkb_active_layout_index
		const name = kb.xkb_layout_names[layoutIndex] || ""
		const m = name.match(/\(([^)]+)\)/) // «EurKEY (US)» — US, «Russian» — RU
		layoutName = (m ? m[1] : name.slice(0, 2)).toUpperCase()
		if (layoutBefore < 0) {
			layoutBefore = layoutIndex
			if (layoutIndex !== 0)
				setLayout(0)
		}
	}

	Process {
		id: layoutProc
		command: ["swaymsg", "-r", "-t", "get_inputs"]
		stdout: StdioCollector { onStreamFinished: gate.layoutRead(text) }
	}
	I3IpcListener {
		subscriptions: ["input"]
		onIpcEvent: if (gate.open) layoutSoon.restart() // событие — на каждую клавиатуру
	}
	Timer {
		id: layoutSoon
		interval: 50
		onTriggered: layoutProc.running = true
	}

	LazyLoader {
		active: gate.open

		PanelWindow {
			id: win
			screen: gate.screen
			color: Theme.bg
			exclusiveZone: 0
			implicitWidth: Math.ceil(menu.width)
			implicitHeight: Math.ceil(menu.height)
			WlrLayershell.layer: WlrLayer.Overlay
			WlrLayershell.keyboardFocus: WlrKeyboardFocus.Exclusive
			WlrLayershell.namespace: "mos-gatekeeper"

			GatekeeperMenu {
				id: menu
				model: rules
				layout: gate.layoutName
				layoutOk: gate.layoutIndex === 0
				now: gate.now
				room: gate.screen ? gate.screen.width : 1920
			}

			// Поле само ничего не показывает: оно нужно «мёртвым» клавишам, их
			// знак приходит готовым текстом (как в MenuPanel.qml).
			TextInput {
				anchors.fill: parent
				focus: true
				color: "transparent"
				cursorDelegate: Item {}
				onTextChanged: {
					if (text === "")
						return
					rules.insert(text)
					clear()
				}
				Keys.onPressed: e => {
					e.accepted = true
					const v = e.nativeScanCode === 55 // V — по месту: KEY_V 47 + 8
					if (v && e.modifiers & Qt.ControlModifier || e.key === Qt.Key_Insert && e.modifiers & Qt.ShiftModifier)
						rules.insert(Quickshell.clipboardText)
					else
						rules.key(e.key, e.text, e.modifiers)
				}
			}
		}
	}
}
