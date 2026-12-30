// Круг кармана passbase: столбцы строки, выбранной в win+p. На экране, пока
// зажаты win+ctrl.
//
// win+ctrl+v в sway — не команда, а сигнал (nop mos-pocketmenu open): круг
// слышит его и появляется под указателем мыши. Сочетания sway, пока он на
// экране, отключены (ShortcutInhibitor), поэтому стрелки приходят сюда.
//
//   - мышь и стрелки — выбор; заранее не выбрано ничего;
//   - отпустили win или ctrl — выбранный столбец ждёт ctrl+v (passbase
//     --pick); щелчок и Enter — сразу; не выбрано или Esc — ничего;
//   - отпустили раньше, чем окно круга получило клавиатуру (за сотые доли
//     секунды), — об этом не узнать: круг закроет Esc или любое нажатие ctrl.
//
// Самих значений здесь нет: круг знает только имена столбцов.
import QtQuick
import Quickshell
import Quickshell.Io
import Quickshell.I3
import Quickshell.Wayland

Scope {
	id: menu

	required property var focusedScreen // какой монитор сейчас в фокусе: функция
	property bool guarded: false        // neugier-guard взведён: ввод — только его окнам
	signal opened()

	property string row: ""     // id строки; "" — карман пуст
	property string name: ""
	property bool open: false
	property bool ready: false  // столбцы известны
	property bool placed: false // круг поставлен (под указателем или в середине)
	property bool moved: false  // мышь сдвинули: выбор — за ней
	property real sx: 0         // откуда
	property real sy: 0
	property real cx: 0
	property real cy: 0

	PocketModel { id: model }

	// Размер круга: треть меньшей стороны экрана, 250–380 точек; в место входит «password» целиком.
	readonly property real size: win.screen ? Math.min(Math.max(Math.min(win.screen.width, win.screen.height) / 3, 250), 380) : 260
	readonly property real outer: size / 2 - 2
	readonly property real inner: outer * 0.4
	readonly property real labelPx: size * 0.052

	readonly property string command: Quickshell.env("MOS_PASSBASE") || "passbase"

	onGuardedChanged: if (guarded) finish(false)

	function press() {
		if (open || guarded || data.running)
			return
		ready = placed = moved = false
		row = name = ""
		model.sel = -1
		model.columns = []
		win.screen = focusedScreen()
		opened()
		open = true // сразу: чем раньше у окна клавиатура, тем вернее оно узнает, что сочетание отпустили
		data.running = true
	}

	Process {
		id: data
		command: [menu.command, "--menu-data"]
		stdout: StdioCollector {
			onStreamFinished: {
				try {
					menu.show(JSON.parse(text))
				} catch (e) {
					console.warn("passbase --menu-data:", e)
					menu.finish(false)
				}
			}
		}
	}

	function show(d) {
		if (!open) // уже отпустили
			return
		row = d.id
		name = d.name
		model.columns = d.columns
		ready = true
	}

	// Столбцы так и не пришли: невидимое окно не должно держать клавиатуру.
	Timer {
		interval: 6000 // дольше, чем passbase ждёт службу
		running: menu.open && !menu.ready
		onTriggered: menu.finish(false)
	}

	// place ставит круг серединой в (x, y), но целиком на экране.
	function place(x, y) {
		const r = size / 2
		sx = x
		sy = y
		cx = Math.min(Math.max(x, r), Math.max(win.width - r, r))
		cy = Math.min(Math.max(y, r), Math.max(win.height - r, r))
		placed = true
	}

	function finish(commit) {
		if (!open)
			return
		open = false
		if (commit && row !== "" && model.sel >= 0)
			Quickshell.execDetached([command, "--pick", row, String(model.sel)])
	}

	readonly property var arrows: ({ [Qt.Key_Up]: -90, [Qt.Key_Right]: 0, [Qt.Key_Down]: 90, [Qt.Key_Left]: 180 })
	function keyPressed(k) {
		if (arrows[k] !== undefined && model.columns.length > 0)
			model.arrow(arrows[k])
		else if (k === Qt.Key_Escape)
			finish(false)
		else if (k === Qt.Key_Return || k === Qt.Key_Enter)
			finish(true)
	}

	I3IpcListener {
		subscriptions: ["binding"]
		onIpcEvent: event => {
			const d = JSON.parse(event.data)
			if (d.binding && d.binding.command === "nop mos-pocketmenu open")
				menu.press()
		}
	}

	// Монитор круга отключили.
	Connections {
		target: Quickshell
		function onScreensChanged() {
			if (menu.open && !Quickshell.screens.includes(win.screen))
				menu.finish(false)
		}
	}

	// Где указатель, sway говорит новому окну, только когда мышь двинут, поэтому
	// просим сами: сдвиг на ноль. Не сообщили и так — круг в середине экрана.
	Timer {
		interval: 20
		repeat: true
		running: menu.open && !menu.placed
		property int tries: 0
		onRunningChanged: tries = 0
		onTriggered: {
			if (++tries > 6)
				menu.place(win.width / 2, win.height / 2)
			else
				I3.dispatch("seat - cursor move 0 0")
		}
	}

	PanelWindow {
		id: win
		visible: menu.open
		color: "transparent"
		anchors { top: true; bottom: true; left: true; right: true }
		exclusionMode: ExclusionMode.Ignore
		WlrLayershell.layer: WlrLayer.Overlay
		WlrLayershell.keyboardFocus: WlrKeyboardFocus.Exclusive
		WlrLayershell.namespace: "mos-pocketmenu"

		ShortcutInhibitor { window: win; enabled: menu.open }

		Item {
			anchors.fill: parent
			focus: true
			Keys.onPressed: e => menu.keyPressed(e.key)
			Keys.onReleased: e => {
				if ([Qt.Key_Meta, Qt.Key_Super_L, Qt.Key_Super_R, Qt.Key_Control].includes(e.key))
					menu.finish(true)
			}
		}

		MouseArea {
			anchors.fill: parent
			hoverEnabled: true
			onEntered: {
				if (!menu.placed)
					menu.place(mouseX, mouseY)
			}
			onPositionChanged: mouse => {
				if (!menu.placed)
					menu.place(mouse.x, mouse.y) // первое, что сообщили, — где указатель
				else if (menu.moved = menu.moved || Math.hypot(mouse.x - menu.sx, mouse.y - menu.sy) > menu.labelPx) // у края экрана указатель сразу вне середины: дрожь — не выбор
					model.point(mouse.x - menu.cx, mouse.y - menu.cy, menu.inner)
			}
			onPressed: mouse => {
				model.point(mouse.x - menu.cx, mouse.y - menu.cy, menu.inner)
				menu.finish(true)
			}
		}

		Ring {
			visible: menu.placed && menu.ready && menu.row !== ""
			x: menu.cx - width / 2
			y: menu.cy - height / 2
			width: menu.size
			height: menu.size
			layouts: model.columns.map(c => ({ label: c }))
			angles: model.angles
			sel: model.sel
			outer: menu.outer
			inner: menu.inner
			glyphs: false
			labelPx: menu.labelPx
			labelW: menu.outer - menu.inner - menu.labelPx * 0.4
		}
		Text { // имя строки — в середине
			visible: menu.placed && menu.ready && menu.row !== ""
			x: menu.cx - width / 2
			y: menu.cy - height / 2
			width: menu.inner * 1.7
			horizontalAlignment: Text.AlignHCenter
			elide: Text.ElideRight
			text: menu.name
			color: Theme.gray3
			font.family: "monospace"
			font.pixelSize: menu.labelPx
		}
		Rectangle { // карман пуст
			visible: menu.placed && menu.ready && menu.row === ""
			x: menu.cx - width / 2
			y: menu.cy - height / 2
			width: empty.implicitWidth + menu.labelPx * 2
			height: empty.implicitHeight + menu.labelPx
			color: Theme.bg
			border.color: Theme.line
			border.width: 1
			Text {
				id: empty
				anchors.centerIn: parent
				text: "pocket is empty"
				color: Theme.gray2
				font.family: "monospace"
				font.pixelSize: menu.labelPx
			}
		}
	}
}
