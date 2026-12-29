// herald: уведомления на экране и окно с историей (win+n). win+n в sway —
// сигнал (nop mos-herald toggle), herald слышит его по событиям sway.
// Правила — HeraldModel.qml, вид — HeraldPopups.qml и HeraldWindow.qml, связь с
// системой (приём, звук, настройки на диске) — HeraldServer.qml.
import QtQuick
import Quickshell
import Quickshell.I3

Scope {
	id: herald

	readonly property alias model: state

	// Что с экраном (задаёт shell.qml).
	property alias recording: state.recording // идёт запись — тишина
	property alias guarded: state.guarded     // neugier-guard взведён — не показывать ничего

	// Монитор в фокусе — заранее: I3 узнаёт его, только когда о нём спросили, и
	// первый ответ пуст.
	readonly property var focusedName: I3.focusedMonitor ? I3.focusedMonitor.name : ""
	function focusedScreen() {
		return Quickshell.screens.find(s => s.name === focusedName) || Quickshell.screens[0] || null
	}

	HeraldModel { id: state }
	HeraldPopups { model: state; focusedScreen: herald.focusedScreen }
	HeraldWindow { model: state; focusedScreen: herald.focusedScreen }

	Timer {
		interval: 200
		repeat: true
		running: state.popups.length > 0 && !state.dodging
		onTriggered: state.tick(interval)
	}
	Timer {
		interval: 60000
		repeat: true
		running: state.history.length > 0
		onTriggered: state.prune()
	}

	I3IpcListener {
		subscriptions: ["binding"]
		onIpcEvent: event => {
			const d = JSON.parse(event.data)
			if (d.binding && d.binding.command === "nop mos-herald toggle")
				state.toggle()
		}
	}
}
