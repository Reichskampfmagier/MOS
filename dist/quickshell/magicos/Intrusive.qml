// Настройки помощников intrusive для графического слоя: что выбрано в
// утилите intrusive (~/.config/magicos/intrusive.json) и время сна из
// clock (служба clockd, ~/.local/state/magicos/clock.json). Время отхода
// ко сну одно на двоих: его меняют и в clock, и в intrusive — хранит его
// clockd, а здесь только читается.
pragma Singleton

import QtQuick
import Quickshell
import Quickshell.Io

Singleton {
	id: conf

	property var data: ({})
	readonly property var eyeSaver: data.eyeSaver || ({})
	readonly property var sleepSaver: data.sleepSaver || ({})
	readonly property var neugierGuard: data.neugierGuard || ({})

	// Время сна, минуты от полуночи. Пока clockd его не записал — как
	// DefaultSleep в internal/clock.
	property int bed: 23 * 60
	property int wake: 7 * 60

	// Файла нет — настройки по умолчанию. Файл испорчен или не читается —
	// остаются последние верные: опечатка не должна выключать помощников.
	FileView {
		id: confFile
		path: Quickshell.env("HOME") + "/.config/magicos/intrusive.json"
		watchChanges: true
		printErrors: false
		blockLoading: true
		onFileChanged: reload()
		onLoaded: conf.readConf(text())
		onLoadFailed: error => {
			if (error === FileViewError.FileNotFound)
				conf.data = ({})
		}
	}

	function readConf(text) {
		try {
			const d = JSON.parse(text)
			if (d && typeof d === "object")
				data = d
		} catch (e) {
			console.warn("intrusive.json:", e)
		}
	}

	FileView {
		id: clockFile
		path: (Quickshell.env("XDG_STATE_HOME") || Quickshell.env("HOME") + "/.local/state") + "/magicos/clock.json"
		watchChanges: true
		printErrors: false
		blockLoading: true
		onFileChanged: reload()
		onLoaded: conf.readClock(text())
	}

	function readClock(text) {
		try {
			const s = JSON.parse(text).Sleep
			if (s) {
				bed = s.Bed
				wake = s.Wake
			}
		} catch (e) {
		}
	}

	// Оба файла — сразу при запуске, до первого шага помощников: иначе они
	// начинали бы с настроек по умолчанию.
	Component.onCompleted: {
		readConf(confFile.text() || "{}")
		readClock(clockFile.text())
	}
}
