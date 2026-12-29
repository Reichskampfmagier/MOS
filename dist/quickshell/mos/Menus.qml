// Меню launch (win+d) и clip (win+v): окна для программ, которые работают,
// только пока меню открыто (internal/menuwin). Сочетания в sway — сигналы
// (nop mos-launch toggle, nop mos-clip toggle). Открыто не больше одного.
import QtQuick
import Quickshell
import Quickshell.I3

Scope {
	id: menus

	required property var focusedScreen // какой монитор сейчас в фокусе: функция
	property bool guarded: false        // neugier-guard взведён: ввод — только его окнам
	signal opened()

	onGuardedChanged: if (guarded) hide()

	function hide() {
		launch.hide()
		clip.hide()
	}

	function toggle(menu) {
		const show = !menu.open && !guarded
		hide()
		if (show) {
			opened()
			menu.show(focusedScreen())
		}
	}

	MenuPanel { id: launch; name: "launch"; cols: 64 }
	MenuPanel { id: clip; name: "clip"; cols: 80 }

	I3IpcListener {
		subscriptions: ["binding"]
		onIpcEvent: event => {
			const d = JSON.parse(event.data)
			const command = d.binding ? d.binding.command : ""
			if (command === "nop mos-launch toggle")
				menus.toggle(launch)
			else if (command === "nop mos-clip toggle")
				menus.toggle(clip)
		}
	}
}
