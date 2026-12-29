// Знак идущей записи экрана (screenspy, службы mos-record@<монитор>):
// оранжевое «◌ rec» в правом верхнем углу мигает, пока запись идёт или
// дописывается. Забытая запись занимает гигабайты в час и видит всё, что на
// экране.
//
// В самой записи знака быть не должно, а рекордер пишет монитор целиком,
// вместе с ним. Поэтому, если есть монитор, который не пишется, знак — на
// нём, с именем записываемого. Пишутся все — в углу каждого, без имени
// (одного глифа мало: ◌ такого размера почти не виден).
//
// Какие мониторы пишутся, говорит systemd: пока служба работает, он держит
// папку mos-record/<монитор> в каталоге сеанса (RuntimeDirectory= в
// службе). За папкой следит inotify — без опроса и своих процессов.
import QtQuick
import Qt.labs.folderlistmodel
import Quickshell
import Quickshell.Io
import Quickshell.Wayland

Scope {
	id: sign

	readonly property string dir: Quickshell.env("XDG_RUNTIME_DIR") + "/mos-record"
	property var recorded: [] // имена мониторов, на которых идёт запись
	property bool lit: true   // фаза мигания
	property bool on: true    // показывать знак: screenspy, вкладка recording, строка sign

	// Мониторы, которые не пишутся: знаку лучше быть там.
	readonly property var free: Quickshell.screens.filter(s => !recorded.includes(s.name))
	readonly property bool apart: free.length > 0

	FileView {
		id: conf
		path: Quickshell.env("HOME") + "/.config/mos/screenspy.json"
		watchChanges: true
		printErrors: false
		blockLoading: true
		onFileChanged: reload()
		onLoaded: {
			try {
				sign.on = !(JSON.parse(text()).recording || {}).no_sign
			} catch (e) {
				console.warn("screenspy.json:", e)
			}
		}
		onLoadFailed: error => {
			if (error === FileViewError.FileNotFound)
				sign.on = true
		}
	}

	// До первой записи папки ещё нет, а следить можно только за той, что есть.
	Process {
		command: ["mkdir", "-p", sign.dir]
		running: true
		onExited: units.folder = "file://" + sign.dir
	}

	FolderListModel {
		id: units
		showFiles: false
		showDirs: true
		onCountChanged: sign.read()
		onStatusChanged: sign.read()
	}

	function read() {
		// Пока папка не задана, модель показывает текущую.
		if (units.status !== FolderListModel.Ready || units.folder.toString() !== "file://" + dir)
			return
		const names = []
		for (let i = 0; i < units.count; i++)
			names.push(units.get(i, "fileName"))
		if (recorded.length === 0)
			lit = true // появляется сразу горящим
		recorded = names
	}

	Timer {
		interval: Theme.progressHalf
		repeat: true
		running: sign.on && sign.recorded.length > 0
		onTriggered: sign.lit = !sign.lit
	}

	Variants {
		model: !sign.on || sign.recorded.length === 0 ? [] : sign.apart ? sign.free : Quickshell.screens

		PanelWindow {
			id: win
			required property var modelData
			screen: modelData
			color: Theme.bg
			anchors { top: true; right: true }
			exclusiveZone: 0 // под строкой sway, а места у окон не отнимает
			WlrLayershell.layer: WlrLayer.Overlay
			WlrLayershell.keyboardFocus: WlrKeyboardFocus.None
			WlrLayershell.namespace: "mos-record-sign"
			mask: Region {} // мышь — насквозь

			implicitWidth: Math.ceil(label.implicitWidth + label.font.pointSize)
			implicitHeight: Math.ceil(label.implicitHeight)

			Text {
				id: label
				anchors.centerIn: parent
				text: Theme.glyphProgress + " rec" + (sign.apart ? " " + sign.recorded.join(" · ") : "")
				color: sign.lit ? Theme.progress : Theme.gray0
				font.family: "monospace"
				font.pointSize: Theme.fontPoint
			}
		}
	}
}
