// Правила herald (HeraldModel.qml). Запускает go test ./internal/shelltest.
import QtQuick
import QtTest
import "../mos"

TestCase {
	id: t
	name: "Herald"
	property var h: null
	property real now: 1e12
	property int beeps: 0
	property var acted: null

	Component { id: comp; HeraldModel { clock: () => t.now; onBeep: t.beeps++; onAct: n => t.acted = n } }

	function init() { now = 1e12; beeps = 0; acted = null; h = createTemporaryObject(comp, t) }
	function allow(app, p) { h.setPerm(app, p || "sound") }
	function send(app, title, more) { h.receive(Object.assign({ app: app, title: title, body: "" }, more || {})) }
	function keys(s) { for (const k of s.split(" ")) k === "M" ? h.key("m", true) : h.key(k, false) }
	function titles(l) { return l.map(p => p.title).join(",") }

	function test_first_time_asks() {
		send("firefox", "a"); send("firefox", "b")
		compare(h.popups.length, 1)
		compare(h.popups[0].kind, "ask")
		h.tick(6000)
		compare(h.popups.length, 0, "вопрос с экрана уходит сам")
		send("firefox", "c"); compare(h.popups.length, 1, "новая попытка — снова вопрос")
		compare(h.popups[0].kind, "ask"); compare(h.popups[0].left, 6000)
		allow("a", "silent"); send("a", "x"); h.show()
		compare(h.row.kind, "ask", "а в окне стоит первым")
		compare(h.notes.length, 2, "ждущее в списке не видно")
		compare(h.notes[0].waiting, 3)
		compare(beeps, 0)
	}
	function test_allow_reveals_waiting() {
		send("firefox", "a"); send("firefox", "b")
		h.show(); keys("s")
		compare(h.perm("firefox"), "sound")
		compare(titles(h.notes), "b,a")
	}
	function test_deny_erases_and_drops() {
		send("spam", "a"); h.show(); keys("enter down down enter")
		compare(h.perm("spam"), "off")
		h.hide(); send("spam", "b")
		compare(h.history.length, 0); compare(h.popups.length, 0)
	}
	function test_question_returns_until_answered() {
		send("firefox", "a"); h.show(); h.hide(); compare(h.popups.length, 0)
		send("firefox", "b"); compare(h.popups[0].kind, "ask")
		allow("firefox"); compare(h.popups.length, 0)
		send("firefox", "c"); compare(titles(h.popups), "c")
	}
	function test_menu_marks_current() {
		allow("a", "silent"); h.show(); keys("right enter")
		const now = h.menu.now
		verify(now >= 0, "то, что стоит сейчас, отмечено")
		compare(h.menu.sel, now)
		keys("down"); compare(h.menu.now, now, "курсор двигается, отметка — нет")
	}
	function test_own_allowed_sound_on_errors() {
		send("mnt", "done"); compare(h.popups.length, 1); compare(beeps, 0)
		send("mnt", "bad", { urgent: true }); compare(beeps, 1)
		h.tick(5999); compare(titles(h.popups), "bad,done")
		h.tick(1); compare(h.popups.length, 0, "ошибка уходит сама"); compare(titles(h.history), "bad,done")
	}
	function test_only_three_shown_and_overflow_waits() {
		allow("a")
		for (const x of "12345") send("a", x)
		compare(titles(h.shown), "5,4,3"); compare(h.more, 2)
		h.tick(6000)
		compare(titles(h.shown), "2,1", "то, что не было видно, время не теряет")
	}
	function test_repeat_merges() {
		allow("a"); send("a", "x"); h.tick(5000); send("a", "x")
		compare(h.history.length, 1); compare(h.history[0].count, 2)
		compare(h.popups.length, 1); compare(h.popups[0].left, 6000)
		send("a", "y"); send("a", "x")
		compare(h.history.length, 3, "складываются только подряд")
	}
	function test_dodging_stops_time() {
		allow("a"); send("a", "x"); h.dodging = true; h.tick(60000)
		compare(h.popups.length, 1)
		h.dodging = false; h.tick(6000); compare(h.popups.length, 0)
	}
	function test_window_marks_seen() {
		allow("a"); send("mnt", "bad", { urgent: true }); h.toggle()
		compare(h.popups.length, 0)
		send("a", "new"); compare(h.popups.length, 0); compare(h.notes.length, 2)
		h.toggle(); compare(h.popups.length, 0); verify(!h.open)
	}
	function test_quiet_then_summary() {
		allow("a"); h.quiet = true; send("a", "1"); send("a", "2")
		send("mnt", "bad", { urgent: true })
		compare(titles(h.popups), "bad", "ошибка MOS видна и в тишине"); compare(beeps, 0)
		h.quiet = false
		compare(h.popups[0].kind, "missed"); compare(h.popups[0].count, 2)
		h.tick(6000); compare(h.popups.length, 0)
	}
	function test_recording_is_quiet_and_overlaps() {
		allow("a"); send("a", "0"); h.quiet = true; h.recording = true
		compare(h.popups.length, 0); h.recording = false; compare(h.popups.length, 0)
		h.quiet = false; compare(h.popups[0].count, 1)
	}
	function test_guard_hides_everything() {
		send("mnt", "bad", { urgent: true }); h.guarded = true
		compare(h.popups.length, 0)
		send("mnt", "bad2", { urgent: true }); send("new", "x"); compare(h.popups.length, 0)
		h.toggle(); verify(!h.open)
		allow("a"); send("a", "x"); send("a", "x")
		h.guarded = false
		compare(h.popups[0].kind, "missed"); compare(h.popups[0].count, 2)
		compare(h.popups.length, 4, "ошибки и вопрос возвращаются сами")
	}
	function test_guard_closes_window() { h.show(); h.guarded = true; verify(!h.open) }
	function test_question_survives_quiet() {
		send("new", "x"); h.recording = true; compare(h.popups.length, 0)
		send("other", "x"); h.recording = false
		compare(h.popups.length, 2); verify(h.popups.every(p => p.kind === "ask" && p.left === 6000))
	}
	function test_own_error_returns_into_quiet() {
		h.recording = true; h.guarded = true; send("mnt", "bad", { urgent: true })
		h.guarded = false; compare(titles(h.popups), "bad")
	}
	function test_missed_line_survives() {
		allow("a"); h.quiet = true; send("a", "1"); send("a", "2"); h.quiet = false
		h.guarded = true; h.guarded = false; compare(h.popups[0].count, 2)
		send("a", "3"); compare(h.popups.map(p => p.kind).join(","), "note,missed")
	}
	function test_missed_counts_repeats() {
		allow("a"); send("a", "x"); send("a", "x"); send("a", "x"); h.quiet = true; h.quiet = false
		compare(h.popups[0].count, 3)
	}
	function test_repeat_keeps_selection() {
		allow("a"); send("b", "other"); allow("b"); send("a", "x"); h.show(); keys("x")
		send("a", "x"); verify(h.asking); compare(h.row.title, "x")
		keys("enter"); compare(titles(h.history), "other")
	}
	function test_unknown_key_drops_question() {
		allow("a"); send("a", "x"); h.show(); keys("x"); h.key("", false); verify(!h.asking); verify(h.open)
	}
	function test_mute_never_lifts_ban_and_restores() {
		allow("a"); send("a", "x"); h.setPerm("a", "off"); h.show(); keys("m"); compare(h.perm("a"), "off")
		h.hide(); h.setPerm("mnt", "sound"); send("mnt", "x"); h.show(); keys("m m"); compare(h.perm("mnt"), "sound")
	}
	function test_day_limit() {
		allow("a"); send("a", "old"); now += h.day - 1; h.prune(); compare(h.history.length, 1)
		now += 1; h.prune(); compare(h.history.length, 0)
	}
	function test_delete_needs_enter() {
		allow("a"); send("a", "1"); send("a", "2"); h.show()
		keys("x x"); compare(h.history.length, 2); verify(h.asking)
		keys("esc"); verify(!h.asking); verify(h.open)
		keys("x down"); verify(!h.asking); compare(h.sel, 0)
		keys("x enter"); compare(titles(h.history), "1")
	}
	function test_selection_follows_row() {
		allow("a"); send("a", "1"); send("a", "2"); h.show(); keys("down x")
		send("a", "3"); compare(h.row.title, "1"); verify(h.asking)
		keys("enter"); compare(titles(h.history), "3,2")
	}
	function test_vanished_row_drops_question() {
		allow("a"); send("a", "old"); now += 1000; send("a", "new"); h.show(); keys("down x")
		now += h.day - 500; h.prune()
		verify(!h.asking); compare(titles(h.history), "new")
	}
	function test_mute() {
		allow("a"); send("a", "1"); h.show(); keys("m"); compare(h.perm("a"), "silent")
		keys("m"); compare(h.perm("a"), "sound")
		keys("M"); verify(h.quiet); keys("M"); verify(!h.quiet)
	}
	function test_act() {
		allow("a"); send("a", "plain"); send("a", "act", { action: "open" }); h.show()
		keys("down f"); compare(acted, null); verify(h.open)
		keys("up f"); compare(acted.title, "act"); verify(!h.open)
	}
	function test_arrows_switch_tabs() {
		send("new", "x"); allow("a"); send("a", "1"); h.show()
		keys("left"); compare(h.tab, 0)
		keys("right"); compare(h.tab, 1, "и со строки вопроса"); compare(h.perm("new"), "ask")
		keys("right"); compare(h.tab, 1); keys("left"); compare(h.tab, 0)
		keys("down x right"); compare(h.tab, 0, "стрелка только снимает вопрос"); verify(!h.asking)
		keys("up enter right"); compare(h.tab, 0, "сначала закрыть выбор"); keys("down enter"); compare(h.perm("new"), "silent")
	}
	function test_settings() {
		send("zed", "1"); h.show(); keys("right")
		compare(h.row.kind, "show"); keys("f down enter"); compare(h.showFor, 10)
		keys("f up up up enter"); compare(h.showFor, 0)
		keys("down enter o"); compare(h.perm("zed"), "off"); compare(h.history.length, 0)
		keys("f esc"); verify(h.open); keys("backspace"); verify(!h.open)
		allow("a"); send("a", "stay"); h.tick(1e9); compare(h.popups.length, 1, "until closed")
	}
	function test_foreign_text() {
		allow("a"); send("a", "x\u202ey\n z", { body: "b".repeat(5000) })
		compare(h.history[0].title, "x?y z"); compare(h.history[0].body.length, h.maxBody)
		send("constructor", "x"); compare(h.perm("constructor"), "ask")
		send("", "x"); compare(h.perm("unknown"), "ask")
	}
	function test_beeps_not_often() {
		allow("a"); send("a", "1"); send("a", "2"); compare(beeps, 1)
		now += 1999; send("a", "3"); compare(beeps, 1)
		now += 1; send("a", "4"); compare(beeps, 2)
		now -= 1e6; send("a", "5"); compare(beeps, 3, "часы перевели назад")
	}
	function test_mos_error_has_no_double_name() {
		send("mnt", "mnt", { body: "busy" }); compare(h.history[0].title, "busy"); compare(h.history[0].body, "")
		send("wifi", "", { body: "lost" }); compare(h.history[0].title, "lost"); compare(h.history[0].body, "")
	}
	function test_replace() {
		allow("a"); const id = h.receive({ app: "a", title: "10%" }); send("a", "other"); now += 5000
		compare(h.receive({ app: "a", title: "20%", replaces: id }), id)
		compare(titles(h.history), "20%,other"); compare(titles(h.popups), "other,20%"); compare(beeps, 1)
		h.show(); keys("x enter")
		verify(h.receive({ app: "a", title: "30%", replaces: id }) !== id, "удалённое — уже новое")
	}
	function test_replace_does_not_hold_screen() {
		allow("a"); const id = h.receive({ app: "a", title: "0" })
		for (let i = 1; i <= 5; i++) { h.tick(1000); h.receive({ app: "a", title: "" + i, replaces: id }) }
		compare(titles(h.popups), "5"); h.tick(1000); compare(h.popups.length, 0)
		h.receive({ app: "a", title: "7", replaces: id }); compare(h.popups.length, 0, "ушедшее не возвращается")
		h.receive({ app: "a", title: "failed", urgent: true, replaces: id }); compare(titles(h.popups), "failed")
	}
	function test_replace_counts_once_and_asks_once() {
		allow("a"); h.quiet = true; const id = h.receive({ app: "a", title: "0" })
		for (let i = 1; i <= 5; i++) h.receive({ app: "a", title: "" + i, replaces: id })
		compare(h.missed, 1); h.quiet = false; h.tick(6000)
		const q = h.receive({ app: "new", title: "0" }); h.tick(6000)
		h.receive({ app: "new", title: "1", replaces: q }); compare(h.popups.length, 0)
	}
	function test_off_answers_zero() { allow("a", "off"); compare(h.receive({ app: "a", title: "x" }), 0) }
	function test_withdraw() {
		allow("a"); const id = h.receive({ app: "a", title: "x", action: "open" })
		h.withdraw(id, false); compare(h.popups.length, 1); compare(h.history[0].action, "")
		h.withdraw(id, true); compare(h.popups.length, 0); compare(h.history.length, 1)
	}
	function test_window_of() {
		const at = (app, desktop, own) => { const w = h.windowOf({ app: app, desktop: desktop, own: !!own }); return w ? w.appId : "" }
		h.windows = [{ appId: "firefox" }, { appId: "org.telegram.desktop" }, { appId: "org.mozilla.Thunderbird" }, { appId: "mos-wifi" }]
		compare(at("Firefox", ""), "firefox"); compare(at("Telegram Desktop", "org.telegram.desktop"), "org.telegram.desktop")
		compare(at("thunderbird", ""), "org.mozilla.Thunderbird"); compare(at("wifi", "", true), "mos-wifi")
		compare(at("wifi", ""), ""); compare(at("fire", ""), "")
	}
	function test_window_gives_action() {
		allow("a"); send("a", "x"); h.show(); keys("f"); compare(acted, null)
		h.windows = [{ appId: "a" }]; verify(h.hints().some(k => k[1] === "go to window")); keys("f"); compare(acted.title, "x")
	}
	function test_opens_own_utility() {
		const row = (app, desktop) => { h.receive({ app: app, title: app + desktop, desktop: desktop }); h.show(); const r = h.row; h.hide(); return r }
		allow("a")
		compare(h.entryOf(row("mnt", "mos-mnt")), "mos-mnt"); compare(h.entryOf(row("a", "mos-mnt")), "")
		compare(h.entryOf(row("mnt", "mos-x; reboot")), ""); compare(h.entryOf(row("mnt", "../mos-mnt")), "")
		row("mnt", "mos-mnt"); h.show(); verify(h.hints().some(k => k[1] === "open")); keys("f"); compare(acted.desktop, "mos-mnt")
	}
	function test_settings_text() {
		allow("a", "off"); send("new", "secret"); send("mnt", "x"); h.showFor = 15
		const s = h.settingsText(); verify(!s.includes("new") && !s.includes("secret"))
		const o = createTemporaryObject(comp, t); verify(o.loadSettings(s))
		compare(o.showFor, 15); compare(o.perm("a"), "off"); compare(o.perm("mnt"), "errors"); compare(o.perm("new"), "")
		verify(!o.loadSettings("{broken")); compare(o.perm("a"), "off")
		verify(o.loadSettings('{"show_for":7,"apps":{"a":"loud","b":"errors","c":"silent"}}'))
		compare(o.showFor, 15); compare(Object.keys(o.perms).join(), "c")
	}
	function test_empty_window() { h.show(); keys("f x enter m up down right down down f esc esc"); verify(!h.open) }
}
