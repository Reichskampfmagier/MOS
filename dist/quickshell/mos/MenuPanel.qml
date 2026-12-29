// Окно одного меню. Рисует строки, которые присылает программа меню (name
// --panel), и передаёт ей клавиши; что эти строки значат, знает только она.
// Разговор — строками JSON, см. internal/menuwin.
//
// Программа запускается, когда меню открывают, и сама выходит вскоре после
// того, как его спрятали.
import QtQuick
import Quickshell
import Quickshell.Io
import Quickshell.Wayland

Scope {
	id: menu

	required property string name
	property int cols: 80
	property int rows: 24

	property bool open: false
	property var screen: null
	property var lines: []   // строки окна: части с цветом
	property var waiting: [] // сказанное, пока программа запускается
	property real startedAt: 0

	signal drawn(var rows) // номера изменившихся строк

	function show(on) {
		screen = on
		lines = []
		open = true
		if (!program.running) // ещё живёт с прошлого показа; повторный запуск quickshell выполнил бы после её выхода
			program.running = true
		greet()
	}
	function hide() {
		if (!open)
			return
		open = false
		send({ type: "hide" })
	}
	function greet() { send({ type: "show", cols: fitCols, rows: fitRows }) }

	readonly property int fitCols: Math.max(20, Math.min(cols, Math.floor((screen ? screen.width : 1920) / cw) - 2))
	readonly property int fitRows: Math.max(8, Math.min(rows, Math.floor((screen ? screen.height : 1080) / lh) - 3))

	onFitColsChanged: resized()
	onFitRowsChanged: resized()
	function resized() {
		if (open)
			send({ type: "size", cols: fitCols, rows: fitRows })
	}

	function send(event) {
		if (ready)
			program.write(JSON.stringify(event) + "\n")
		else
			waiting.push(event)
	}
	property bool ready: false

	Process {
		id: program
		command: [menu.name, "--panel"]
		stdinEnabled: true
		onStarted: {
			menu.startedAt = Date.now()
			menu.ready = true
			const said = menu.waiting
			menu.waiting = []
			said.forEach(menu.send)
		}
		stdout: SplitParser { onRead: line => menu.read(line) }
		onExited: (code, status) => {
			menu.ready = false
			menu.waiting = []
			if (!menu.open)
				return
			// Меню открыли в тот миг, когда программа прошлого показа уже выходила.
			if (code === 0 && Date.now() - menu.startedAt > 1000) {
				menu.greet()
				Qt.callLater(() => program.running = true)
				return
			}
			menu.failed("the menu stopped unexpectedly")
		}
		onRunningChanged: {
			if (!running && !menu.ready && menu.waiting.length > 0) // программы нет: exited не приходит
				menu.failed("cannot start " + menu.name)
		}
	}
	function failed(why) {
		waiting = []
		open = false
		Quickshell.execDetached(["notify-send", "-a", name, "-u", "critical", "--", name, why])
	}

	function read(line) {
		const r = JSON.parse(line)
		if (r.rows) {
			for (const i in r.rows)
				lines[i] = r.rows[i]
			drawn(Object.keys(r.rows))
		}
		if (r.hide)
			open = false
	}

	// Монитор меню отключили.
	Connections {
		target: Quickshell
		function onScreensChanged() {
			if (menu.open && !Quickshell.screens.includes(menu.screen))
				menu.hide()
		}
	}

	// Сетка знаков: cw — ширина знака, lh — высота строки.
	readonly property real cw: metrics.advanceWidth
	readonly property real lh: Math.ceil(metrics.height)
	FontMetrics { id: font; font.family: "monospace"; font.pointSize: Theme.fontPoint }
	TextMetrics {
		id: metrics
		font.family: "monospace"
		font.pointSize: Theme.fontPoint
		text: "M"
	}

	LazyLoader {
		active: menu.open

		PanelWindow {
			screen: menu.screen
			color: Theme.bg
			exclusiveZone: 0
			implicitWidth: Math.ceil(menu.fitCols * menu.cw)
			implicitHeight: menu.fitRows * menu.lh
			WlrLayershell.layer: WlrLayer.Overlay
			// Сочетания sway работают: та же клавиша прячет меню.
			WlrLayershell.keyboardFocus: WlrKeyboardFocus.Exclusive
			WlrLayershell.namespace: "mos-" + menu.name

			// Поле само ничего не показывает и клавиш не видит (их берёт Keys). Оно нужно «мёртвым» клавишам: знак,
			// собранный из двух (´ и e — é), приходит не клавишей, а готовым текстом, и только в поле ввода.
			TextInput {
				anchors.fill: parent
				focus: true
				color: "transparent"
				cursorDelegate: Item {}
				onTextChanged: {
					if (text === "")
						return
					menu.send({ type: "paste", text: text })
					clear()
				}
				Keys.onPressed: e => {
					e.accepted = true
					const v = e.nativeScanCode === 55 // V — по месту: KEY_V 47 + 8
					if (v && e.modifiers & Qt.ControlModifier || e.key === Qt.Key_Insert && e.modifiers & Qt.ShiftModifier)
						menu.send({ type: "paste", text: Quickshell.clipboardText })
					else
						menu.key(e, false)
				}
				Keys.onReleased: e => {
					e.accepted = true
					if (!e.isAutoRepeat)
						menu.key(e, true)
				}

				WheelHandler { // колесо — стрелки, как в терминале
					acceptedDevices: PointerDevice.Mouse | PointerDevice.TouchPad
					property real turned: 0
					onWheel: e => {
						turned += e.angleDelta.y
						const step = 40 // щелчок колеса — 120: три строки
						for (; Math.abs(turned) >= step; turned -= Math.sign(turned) * step)
							menu.send({ type: "key", key: turned > 0 ? Qt.Key_Up : Qt.Key_Down })
					}
				}

				Repeater {
					model: menu.fitRows
					MenuRow {
						id: row
						required property int index
						y: index * menu.lh
						cw: menu.cw
						lh: menu.lh
						base: font.ascent
						segs: menu.lines[index] || []
						Connections {
							target: menu
							function onDrawn(rows) {
								if (rows.includes(String(row.index)))
									row.segs = menu.lines[row.index]
							}
						}
					}
				}
			}
		}
	}

	function key(e, up) {
		if (e.modifiers & Qt.MetaModifier)
			return // сочетания с win — для sway
		send({
			type: "key", key: e.key, scan: e.nativeScanCode, text: e.text, up: up, repeat: e.isAutoRepeat,
			shift: !!(e.modifiers & Qt.ShiftModifier), ctrl: !!(e.modifiers & Qt.ControlModifier), alt: !!(e.modifiers & Qt.AltModifier)
		})
	}
}
