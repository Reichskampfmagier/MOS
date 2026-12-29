// Связь herald с системой: принимает уведомления по обычному протоколу Linux
// (org.freedesktop.Notifications), выполняет их действия, пищит, хранит
// разрешения и длительность показа. Правила — в HeraldModel.qml.
//
// Хранится в ~/.config/mos/herald.json; текстов уведомлений там нет. Тишина,
// включённая вручную, — до выхода из системы: $XDG_RUNTIME_DIR/mos-herald.json,
// чтобы пережить перезапуск quickshell.
import QtQuick
import Quickshell
import Quickshell.Io
import Quickshell.Services.Notifications
import Quickshell.Wayland

Scope {
	id: server

	required property var model

	// live — уведомления, действия которых ещё можно выполнить: номер строки
	// истории → уведомление. Вместе с ним в памяти лежит и присланная картинка,
	// поэтому таких не больше maxLive; у старых остаётся только переход к окну.
	property var live: new Map()
	readonly property int maxLive: 50

	NotificationServer {
		bodySupported: true
		actionsSupported: true
		persistenceSupported: true
		onNotification: n => {
			n.tracked = true
			server.take(n, 0)
		}
	}

	// actionOf — главное действие: то, что программа делает по щелчку, иначе первое.
	function actionOf(n) {
		return n.actions.find(a => a.identifier === "default") || n.actions[0] || null
	}

	function take(n, replaces) {
		const a = actionOf(n)
		const id = model.receive({
			app: n.appName, title: n.summary, body: n.body, desktop: n.desktopEntry,
			urgent: n.urgency === NotificationUrgency.Critical,
			action: a ? a.identifier === "default" ? "open" : a.text || a.identifier : "",
			replaces: replaces
		})
		if (id === 0) {
			if (replaces !== 0)
				drop(replaces)
			else
				n.dismiss()
			return
		}
		const was = live.get(id)
		live.delete(id)
		live.set(id, n) // последним: старые — в начале
		if (was !== n) {
			watch(n)
			if (was)
				was.dismiss() // такое же ещё раз: строка одна, действие — у нового
		}
		if (live.size > maxLive)
			drop(live.keys().next().value)
	}

	function idOf(n) {
		for (const [id, x] of live)
			if (x === n)
				return id
		return 0
	}

	// watch — программа меняет своё уведомление на месте (заголовок, текст,
	// срочность и действия — отдельными сигналами одного вызова) или закрывает его.
	function watch(n) {
		let waiting = false
		const changed = () => {
			if (waiting)
				return
			waiting = true
			Qt.callLater(() => {
				waiting = false
				const id = server.idOf(n)
				if (id !== 0)
					server.take(n, id)
			})
		}
		n.summaryChanged.connect(changed)
		n.bodyChanged.connect(changed)
		n.urgencyChanged.connect(changed)
		n.actionsChanged.connect(changed)
		n.closed.connect(reason => {
			const id = server.idOf(n)
			if (id === 0)
				return // отпустили сами
			server.live.delete(id)
			server.model.withdraw(id, reason === NotificationCloseReason.CloseRequested)
		})
	}

	// forget — отпустить уведомление; drop — и убрать действие из истории.
	function forget(id) {
		const n = live.get(id)
		live.delete(id)
		if (n)
			n.dismiss()
	}
	function drop(id) {
		forget(id)
		model.withdraw(id, false)
	}

	Connections {
		target: server.model
		// Строки больше нет (удалили, прошли сутки) — программе больше нечего ждать.
		function onHistoryChanged() { Qt.callLater(server.sweep) }
		function onAct(note) { server.act(note) }
		function onBeep() { sound.running = true }
	}

	function sweep() {
		const kept = new Set(model.history.map(h => h.id))
		for (const id of Array.from(live.keys()))
			if (!kept.has(id))
				forget(id)
	}

	function act(note) {
		const n = live.get(note.id)
		const a = n ? actionOf(n) : null
		const own = !a || a.identifier === "default" // другое действие само знает, что открыть
		const w = own ? model.windowOf(note) : null
		if (a)
			a.invoke()
		if (w)
			w.activate()
		else if (!a && model.entryOf(note) !== "") // через sway: не в службе mos-shell, перезапуск её окно не закроет
			Quickshell.execDetached(["swaymsg", "exec", "gio launch /usr/share/applications/" + model.entryOf(note) + ".desktop"])
	}

	// Окна — от sway, без опроса.
	Binding {
		target: server.model
		property: "windows"
		value: ToplevelManager.toplevels.values
	}

	Process {
		id: sound
		command: ["pw-play", "--media-role", "Notification", Quickshell.shellPath("herald.wav")]
	}

	// --- Настройки на диске. ---

	readonly property string dir: Quickshell.env("HOME") + "/.config/mos"
	property bool ready: false // прочитано: можно и записывать
	property bool unreadable: false
	property string stored: ""

	FileView {
		id: file
		path: server.dir + "/herald.json"
		printErrors: false
		blockLoading: true
		atomicWrites: true
		onLoadFailed: error => server.unreadable = error !== FileViewError.FileNotFound
		onSaveFailed: error => console.warn("herald.json:", FileViewError.toString(error))
	}

	// Испорченный файл откладывается рядом: первая же запись его бы стёрла.
	FileView {
		id: broken
		path: server.dir + "/herald.json.broken"
		preload: false
		printErrors: false
	}

	Process {
		id: mkdir
		command: ["mkdir", "-p", server.dir]
		onExited: file.setText(server.stored)
	}

	readonly property string settings: model.settingsText()
	onSettingsChanged: save()

	function save() {
		if (!ready || settings === stored)
			return
		stored = settings
		mkdir.running = true
	}

	// Файл может пережить выход (остались на tty2), поэтому с адресом sway:
	// он у каждого входа свой.
	readonly property string session: Quickshell.env("SWAYSOCK") || ""

	FileView {
		id: quietFile
		path: Quickshell.env("XDG_RUNTIME_DIR") + "/mos-herald.json"
		printErrors: false
		blockLoading: true
		atomicWrites: true
	}
	Connections {
		target: server.model
		function onQuietChanged() { quietFile.setText(JSON.stringify({ session: server.session, quiet: server.model.quiet })) }
	}

	function restoreQuiet() {
		try {
			const s = JSON.parse(quietFile.text())
			if (s.session === session && s.quiet === true)
				model.quiet = true
		} catch (e) { // файла нет — тишины не было
		}
	}

	Component.onCompleted: {
		restoreQuiet()
		const old = file.text()
		if (unreadable) {
			console.warn("herald.json cannot be read: settings will not be saved")
			return
		}
		if (old !== "" && !model.loadSettings(old)) {
			console.warn("herald.json is broken: kept as herald.json.broken, using defaults")
			broken.setText(old)
		}
		stored = model.settingsText()
		ready = true
	}
}
