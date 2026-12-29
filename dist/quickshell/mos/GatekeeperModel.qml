// Правила окна пароля gatekeeper, без экрана: что сказал агент (read), что
// нажали (key). Сам пароль проверяет агент — cmd/gatekeeper, там же попытки и
// очередь запросов. Вид — GatekeeperMenu.qml, окно и связь — Gatekeeper.qml.
import QtQuick

QtObject {
	id: m

	// Охрана взведена или идёт перерыв eye-saver: запрос ждёт, окна нет.
	property bool held: false

	property var request: null    // {id, message, action, user}
	property string typed: ""
	property string phase: ""     // "", checking, wrong, again, denied
	property var notes: []        // again: почему — под полем
	property int left: 2          // попыток осталось
	property bool caps: false     // Caps Lock: видно по набранной букве
	property real picked: 0       // мс: с какого момента мигает место ввода

	readonly property bool open: request !== null && !held
	readonly property bool typing: open && phase !== "checking" && phase !== "denied"

	property var clock: () => Date.now()

	signal send(var message)

	onHeldChanged: typed = ""

	function read(e) {
		if (e.type === "ask") {
			clear()
			left = e.left
			request = { id: e.id, message: e.message || "", action: e.action || "", user: e.user || "" }
			return
		}
		if (!request || e.id !== request.id)
			return
		typed = ""
		picked = clock()
		notes = e.notes || []
		if (e.type === "done")
			clear()
		else
			phase = e.type
		if (e.type === "wrong")
			left = e.left
		else if (e.type === "denied")
			left = 0
	}

	// clear — запроса больше нет (или агент упал: polkit отказал программе сам).
	function clear() {
		request = null
		typed = phase = ""
		notes = []
		caps = false
		picked = clock()
	}

	// insert — текст в поле: буква или вставка. Перенос строки из буфера — не пароль.
	function insert(text) {
		if (typing)
			typed += text.replace(/[\x00-\x1f\x7f]/g, "")
	}

	// key — клавиша: Enter — проверить, Esc — отказать, Backspace стирает
	// знак, с Ctrl или Alt — всё, буквы — в поле.
	function key(key, text, modifiers) {
		if (!typing || modifiers & Qt.MetaModifier)
			return
		const mods = modifiers & (Qt.ControlModifier | Qt.AltModifier)
		if (key === Qt.Key_Return || key === Qt.Key_Enter) {
			if (typed === "")
				return
			const password = typed
			typed = ""
			notes = []
			phase = "checking"
			send({ type: "answer", id: request.id, password: password })
		} else if (key === Qt.Key_Escape) {
			const id = request.id
			clear() // окно закрывается сразу
			send({ type: "cancel", id: id })
		} else if (key === Qt.Key_Backspace) {
			typed = mods ? "" : Array.from(typed).slice(0, -1).join("")
		} else if (text.length > 0 && !mods && text.charCodeAt(0) >= 32 && text.charCodeAt(0) !== 127) {
			insert(text)
			// Caps Lock: буква заглавная без Shift или строчная с Shift.
			const up = text.toUpperCase()
			if (up !== text.toLowerCase())
				caps = (text === up) !== !!(modifiers & Qt.ShiftModifier)
		}
	}
}
