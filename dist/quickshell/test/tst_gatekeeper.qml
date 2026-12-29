// Правила окна пароля (GatekeeperModel.qml).
import QtQuick
import QtTest
import "../mos"

TestCase {
	id: t
	name: "Gatekeeper"
	property var m: null
	property var sent: []

	Component { id: comp; GatekeeperModel { onSend: e => t.sent.push(e) } }

	function init() { sent = []; m = createTemporaryObject(comp, t) }
	function ask(id) { m.read({ type: "ask", id: id, message: "run", action: "org.x", left: 2 }) }
	function type(s) { for (const c of s) m.key(0, c, c !== c.toLowerCase() ? Qt.ShiftModifier : 0) }
	function enter() { m.key(Qt.Key_Return, "\r", 0) }

	function test_password_goes_once() {
		ask(1); verify(m.open); enter(); compare(sent.length, 0, "пустое поле — не попытка")
		type("Ab c"); enter(); enter()
		compare(sent.length, 1); compare(sent[0].password, "Ab c"); compare(sent[0].id, 1)
		compare(m.typed, "", "пароль в окне не остаётся"); compare(m.phase, "checking")
		type("x"); compare(m.typed, "", "пока проверяют, не набрать")
		m.read({ type: "done", id: 1 }); verify(!m.open)
	}
	function test_wrong_then_denied() {
		ask(1); type("a"); enter(); m.read({ type: "wrong", id: 1, left: 1 })
		compare(m.left, 1); type("b"); compare(m.typed, "b"); enter()
		m.read({ type: "denied", id: 1 }); compare(m.left, 0); verify(m.open); verify(!m.typing)
		m.key(Qt.Key_Escape, "", 0); compare(sent.length, 2)
	}
	function test_esc_refuses() {
		ask(1); type("abc"); m.key(Qt.Key_Escape, "\x1b", 0)
		verify(!m.open); compare(sent[0].type, "cancel"); compare(m.typed, "")
		m.read({ type: "done", id: 1 }); ask(2); verify(m.open)
	}
	function test_erase() {
		ask(1); type("abc"); m.key(Qt.Key_Backspace, "\b", 0); compare(m.typed, "ab")
		m.key(Qt.Key_Backspace, "\x7f", Qt.ControlModifier); compare(m.typed, "")
		m.insert("pa\nss\n"); compare(m.typed, "pass")
		m.key(Qt.Key_Q, "q", Qt.MetaModifier); compare(m.typed, "pass")
	}
	function test_held() {
		m.held = true; ask(1); verify(!m.open); type("a"); compare(m.typed, "")
		m.held = false; verify(m.open)
		type("a"); m.held = true; m.held = false; compare(m.typed, "", "набранное до охраны стёрто")
		m.held = true; m.read({ type: "done", id: 1 }); m.held = false; verify(!m.open, "программа передумала")
	}
	function test_reason_is_shown() {
		ask(1); type("a"); enter(); m.read({ type: "again", id: 1, notes: ["locked"] })
		compare(m.notes[0], "locked"); compare(m.left, 2); type("b"); compare(m.typed, "b")
	}
	function test_caps() {
		ask(1); m.key(0, "A", 0); verify(m.caps); m.key(0, "A", Qt.ShiftModifier); verify(!m.caps)
	}
	function test_stale() { ask(2); m.read({ type: "done", id: 1 }); verify(m.open) }
}
