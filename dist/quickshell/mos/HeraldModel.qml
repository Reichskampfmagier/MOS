// herald — уведомления: состояние и правила, без окон. Что показать на
// экране, что — в истории, кому можно присылать, что делает клавиша. Окна
// (HeraldPopups, HeraldWindow) только рисуют это и передают сюда события;
// поэтому всё проверяется тестами без экрана (dist/quickshell/test).
//
// Время идёт через tick (сколько прошло) и clock (который час): своих
// таймеров здесь нет.
import QtQuick

QtObject {
	id: m

	// --- Настройки: то, что переживёт выход из системы. ---

	// perms — кому что можно: имя программы → "sound", "errors" (звук только
	// у ошибок), "silent", "off" или "ask" (ещё не ответили).
	property var perms: ({})
	property int showFor: 6 // секунд на экране; 0 — пока не закроют
	readonly property var durations: [3, 6, 10, 15, 30, 0]

	// Утилиты MOS: им можно сразу, иначе первая же ошибка потеряется за вопросом.
	property var ownApps: ["arkancrypt", "bluetooth", "clip", "clock", "disktool", "launch", "minicommander", "mnt", "monitortool", "passbase", "powermenu", "screenspy", "volume", "wifi"]

	// --- Состояние. ---

	property var history: []        // новые первыми
	property var popups: []         // на экране, новые первыми: kind — "note", "ask", "missed"
	property bool quiet: false      // тишина включена вручную
	property bool recording: false  // идёт запись экрана
	property bool guarded: false    // neugier-guard взведён
	property bool dodging: false    // мышь рядом: уведомления спрятаны, их время стоит
	property int missed: 0          // не показано из-за тишины или охраны

	readonly property bool hushed: quiet || recording
	readonly property int maxShown: 3
	readonly property var shown: popups.slice(0, maxShown)
	readonly property int more: Math.max(popups.length - maxShown, 0)

	readonly property int day: 24 * 3600 * 1000
	readonly property int maxTitle: 200
	readonly property int maxBody: 1000

	property var windows: [] // открытые окна: {appId}; ведёт тот, кто знает о них
	readonly property int beepGap: 2000 // писк — не чаще
	property real beeped: 0

	property var clock: () => Date.now()
	property int nextId: 1

	signal act(var note)  // выполнить действие уведомления или перейти к окну программы
	signal beep()         // пора пискнуть
	signal arrived()      // на экране появилось новое

	onHushedChanged: settle()
	onGuardedChanged: settle()

	// --- Приём. ---

	// safe — чужой текст одной строкой: управляющие знаки и знаки
	// направления письма видны как «?», как у theme.Safe.
	function safe(s, limit) {
		s = String(s || "").replace(/\s+/g, " ").trim()
			.replace(/[\u0000-\u001f\u007f-\u009f\u200b-\u200f\u2028-\u202e\u2060-\u2069\ufeff]/g, "?")
		return s.length > limit ? s.slice(0, limit - 1) + "…" : s
	}

	function cut(s, n) { return s.length > n ? s.slice(0, Math.max(n - 1, 0)) + "…" : s }
	function pad(s, n) { return s.length >= n ? s : s + " ".repeat(n - s.length) }

	function isOwn(app) { return ownApps.includes(app) }

	function perm(app) {
		// hasOwnProperty: имя программы — чужое, "constructor" тоже бывает.
		return Object.prototype.hasOwnProperty.call(perms, app) ? perms[app] : isOwn(app) ? "errors" : ""
	}

	// receive — пришло уведомление: {app, title, body, urgent, action, desktop,
	// replaces}. action — подпись действия, desktop — имя .desktop-файла
	// программы, replaces — номер прошлого, вместо которого это. Отвечает
	// номером строки истории; 0 — программе запрещено.
	function receive(raw) {
		const app = safe(raw.app, 40) || "unknown"
		let p = perm(app)
		if (p === "off")
			return 0
		if (p === "") {
			setPerm(app, "ask")
			p = "ask"
		} else if (!Object.prototype.hasOwnProperty.call(perms, app)) {
			setPerm(app, p) // своя утилита прислала впервые — теперь она есть в настройках
		}
		// Не ответили — вопрос всплывает при каждой попытке, но на экране он у программы один.
		const old = raw.replaces ? history.find(h => h.id === raw.replaces) : null
		if (p === "ask" && !old)
			push({ kind: "ask", id: "ask " + app, app: app, title: "", body: "", count: 1, urgent: false, own: false })
		const n = {
			kind: "note", id: nextId++, app: app, own: isOwn(app),
			title: safe(raw.title, maxTitle), body: safe(raw.body, maxBody),
			urgent: !!raw.urgent, action: safe(raw.action, 40), desktop: safe(raw.desktop, 100),
			time: clock(), count: 1
		}
		// Ошибки утилит MOS приходят с именем утилиты вместо заголовка: оно уже на рамке.
		if (n.title === "" || n.title.toLowerCase() === app.toLowerCase() && n.body !== "") {
			n.title = safe(raw.body, maxTitle)
			n.body = n.body.length > maxTitle ? n.body : ""
		}
		// Такое же, как прошлое от этой программы, — то же самое ещё раз.
		const same = history.find(h => h.app === app)
		if (old)
			n.id = old.id
		else if (same && same.title === n.title && same.body === n.body && same.urgent === n.urgent) {
			n.count = same.count + 1
			n.id = same.id
		}
		// Одним изменением: иначе выбранная строка на миг пропала бы, а X и Enter достались соседней.
		keepSelection(() => history = [n].concat(fresh().filter(h => h.id !== n.id)))
		// Замена — то же уведомление с новым текстом (сколько скачано): на экране
		// меняется на месте, срок прежний, ушедшее не возвращается, писка нет.
		// Стало ошибкой — это уже новость.
		if (old && (old.urgent || !n.urgent)) {
			const renew = x => x.id === n.id ? Object.assign({}, n, { left: x.left }) : x
			popups = popups.map(renew)
			parked = parked.map(renew)
		} else if (p !== "ask" && push(n) && (p === "sound" || p === "errors" && n.urgent))
			beepOnce()
		return n.id
	}

	function beepOnce() {
		const past = clock() - beeped
		if (past >= 0 && past < beepGap)
			return // несколько подряд — один писк
		beeped = clock()
		beep()
	}

	// withdraw — программа забрала уведомление или больше не ждёт действия: с
	// экрана (gone) оно уходит, в истории остаётся, но уже без действия.
	function withdraw(id, gone) {
		if (gone)
			popups = popups.filter(p => p.id !== id)
		if (history.some(h => h.id === id && h.action !== ""))
			keepSelection(() => history = history.map(h => h.id === id ? Object.assign({}, h, { action: "" }) : h))
	}

	// windowOf — окно программы, приславшей уведомление, или null. Связи между
	// ними система не даёт, только имена: у окна — appId, у уведомления — имя
	// .desktop-файла и своё.
	function windowOf(n) {
		const names = [n.desktop, n.desktop.replace(/\.desktop$/, ""), n.app].concat(n.own ? ["mos-" + n.app] : [])
			.filter(s => s !== "").map(s => s.toLowerCase())
		for (const name of names) {
			const w = windows.find(w => String(w.appId).toLowerCase() === name)
				|| windows.find(w => String(w.appId).toLowerCase().endsWith("." + name))
			if (w)
				return w
		}
		return null
	}

	// Вопрос о разрешении и ошибка MOS не теряются: спрятанные тишиной или
	// охраной, они ждут в parked и потом всплывают сами. Остальное — в счёт missed.
	property var parked: []
	function lasting(p) { return p.kind === "ask" || p.kind === "note" && p.own && p.urgent }
	function mayShow(p) { return !guarded && (!hushed || p.kind === "note" && p.own && p.urgent) }

	readonly property int life: showFor === 0 ? -1 : showFor * 1000 // сколько висеть на экране, у всех одинаково

	// push — на экран, если можно; отвечает, можно ли при этом пискнуть.
	function push(p) {
		if (open)
			return !hushed && !guarded
		p = Object.assign({ left: life }, p)
		if (!mayShow(p)) {
			if (lasting(p))
				parked = [p].concat(parked.filter(x => x.id !== p.id))
			else
				missed++
			return false
		}
		popups = [p].concat(popups.filter(x => x.id !== p.id))
		arrived()
		return !hushed
	}

	// settle — тишина или охрана началась или кончилась: с экрана уходит то,
	// чему теперь нельзя, возвращается то, чему снова можно, и, когда всё
	// кончилось, — одна строка о пропущенном.
	function settle() {
		if (guarded)
			hide() // окно выдало бы переписку
		const gone = popups.filter(p => !mayShow(p))
		const back = parked.filter(mayShow)
		parked = gone.filter(lasting).map(p => Object.assign({}, p, { left: life })).concat(parked.filter(p => !mayShow(p)))
		missed += gone.filter(p => !lasting(p)).reduce((sum, p) => sum + p.count, 0)
		let next = back.concat(popups.filter(mayShow))
		if (!hushed && !guarded && missed > 0 && !open) {
			next = [{ kind: "missed", id: nextId++, app: "herald", title: "", body: "", count: missed, urgent: false, own: true, left: life }].concat(next)
			missed = 0
		}
		const more = next.some(p => !popups.includes(p))
		popups = next
		if (more)
			arrived()
	}

	// tick — прошло ms: время идёт только у того, что сейчас видно.
	function tick(ms) {
		if (dodging || popups.length === 0)
			return
		popups = popups.map((p, i) => i < maxShown && p.left >= 0 ? Object.assign({}, p, { left: Math.max(p.left - ms, 0) }) : p)
			.filter(p => p.left !== 0)
	}

	function fresh() {
		const now = clock()
		return history.filter(h => now - h.time < day)
	}

	// prune — старше суток не хранится, в том числе ждущее ответа.
	function prune() {
		const f = fresh()
		if (f.length !== history.length)
			keepSelection(() => history = f)
	}

	// --- Разрешения. ---

	// settingsText и loadSettings — то, что хранится на диске: длительность и
	// ответы. Программы без ответа и тексты уведомлений туда не попадают.
	function settingsText() {
		const apps = {}
		for (const a of Object.keys(perms).sort())
			if (perms[a] !== "ask")
				apps[a] = perms[a]
		return JSON.stringify({ show_for: showFor, apps: apps }, null, "\t") + "\n"
	}
	function loadSettings(text) {
		let d = null
		try {
			d = JSON.parse(text)
		} catch (e) {
		}
		if (!d || typeof d !== "object")
			return false
		if (durations.includes(d.show_for))
			showFor = d.show_for
		const next = {}
		for (const a of Object.keys(d.apps || {}))
			if (permChoices(a).includes(d.apps[a]))
				next[a] = d.apps[a]
		perms = next
		return true
	}

	function setPerm(app, p) {
		const next = Object.assign({}, perms)
		next[app] = p
		if (p === "sound" || p === "errors")
			loud[app] = p
		const was = perm(app)
		keepSelection(() => {
			perms = next
			if (p === "off" && was === "ask")
				history = history.filter(h => h.app !== app) // ждало ответа — стирается
		})
		if (p !== "ask") {
			const stays = x => x.app !== app || x.kind !== "ask" && p !== "off"
			popups = popups.filter(stays)
			parked = parked.filter(stays)
		}
	}

	property var loud: ({}) // как звучала программа до M: "sound" или "errors"

	function permChoices(app) {
		return isOwn(app) ? ["sound", "errors", "silent", "off"] : ["sound", "silent", "off"]
	}
	readonly property var permLetters: ({ s: "sound", e: "errors", m: "silent", o: "off" })

	// --- Окно (win+n). ---

	property bool open: false
	property int tab: 0        // 0 — notifications, 1 — settings
	property int sel: 0        // выбранная строка вкладки
	property bool asking: false // вопрос «delete?» у выбранной строки
	property var menu: null    // открытый выбор: {items: [{key, label, value}], sel, now}; now — что стоит сейчас, -1 — ничего

	// notes — строки вкладки notifications: сначала вопросы о разрешении, потом история.
	readonly property var notes: Object.keys(perms).filter(a => perms[a] === "ask").sort()
		.map(a => ({ kind: "ask", id: "ask " + a, app: a, waiting: history.reduce((s, h) => s + (h.app === a ? h.count : 0), 0) }))
		.concat(history.filter(h => perm(h.app) !== "ask"))
	// Программы, которые хоть раз прислали уведомление: сначала чужие, потом утилиты MOS.
	readonly property var settings: [{ kind: "show", id: "show" }].concat(
		Object.keys(perms).filter(a => !isOwn(a)).sort().concat(Object.keys(perms).filter(isOwn).sort())
			.map(a => ({ kind: "app", id: "app " + a, app: a, perm: perm(a), own: isOwn(a) })))
	readonly property var rows: tab === 0 ? notes : settings
	readonly property var row: rows[sel] || null

	// keepSelection — список меняется, а выбранной остаётся та же строка;
	// её не стало — вопрос и выбор снимаются.
	function keepSelection(change) {
		const id = row ? row.id : null
		const old = sel
		change()
		const i = rows.findIndex(r => r.id === id)
		if (i < 0) {
			asking = false
			menu = null
		}
		sel = i >= 0 ? i : Math.max(Math.min(old, rows.length - 1), 0)
	}

	function show() {
		prune()
		popups = []
		parked = []
		missed = 0
		tab = 0
		sel = 0
		asking = false
		menu = null
		dodging = false
		open = true
	}
	function hide() {
		open = asking = false
		menu = null
	}
	function toggle() {
		if (open)
			hide()
		else if (!guarded) // окно под охраной выдало бы переписку
			show()
	}

	// entryOf — .desktop-файл утилиты MOS, которую можно открыть из
	// уведомления, когда её окна нет; пусто — нечего. Имя прислала программа и
	// могла прислать любое, поэтому годится только вид mos-….
	function entryOf(n) { return n.own && /^mos-[a-z]+$/.test(n.desktop) ? n.desktop : "" }

	function canAct(r) { return !!r && r.kind === "note" && (r.action !== "" || windowOf(r) !== null || entryOf(r) !== "") }

	function hints() {
		if (asking)
			return [["enter", "confirm"], ["esc", "cancel"]]
		if (menu)
			return [["↑↓", "move"], ["enter", "choose"], ["esc", "cancel"]]
		const out = []
		if (tab === 1) {
			out.push(["f", "change"])
		} else if (row && row.kind === "ask") {
			out.push(["enter", "choose"])
		} else if (row) {
			if (canAct(row))
				out.push(["f", row.action || (windowOf(row) ? "go to window" : "open")])
			out.push(["x", "delete"])
			if (perm(row.app) !== "off")
				out.push(["m", soundOf(row.app) ? "mute" : "unmute"])
		}
		return out.concat([["shift+m", quiet ? "end quiet" : "quiet"], tab === 0 ? ["→", "settings"] : ["←", "notifications"], ["esc", "close"]])
	}

	function soundOf(app) { return ["sound", "errors"].includes(perm(app)) }

	function durationLabel(s) { return s === 0 ? "until closed" : s + " s" }

	function openMenu() {
		if (!row)
			return
		const items = row.kind === "show"
			? durations.map(d => ({ key: "", label: durationLabel(d), value: d }))
			: permChoices(row.app).map(p => ({ key: Object.keys(permLetters).find(k => permLetters[k] === p), label: p, value: p }))
		const now = row.kind === "show" ? showFor : row.perm
		const at = items.findIndex(i => i.value === now)
		menu = { items: items, sel: Math.max(at, 0), now: at }
	}

	function pick(value) {
		menu = null
		if (row.kind === "show")
			showFor = value
		else
			setPerm(row.app, value)
	}

	// key — клавиша в открытом окне: "up", "down", "left", "right", "enter",
	// "esc", латинская буква места на клавиатуре, "" — любая другая;
	// shift — с Shift.
	function key(k, shift) {
		if (k === "backspace")
			k = "esc"
		if (asking) {
			if (k === "x")
				return // повторное нажатие ничего не меняет
			asking = false
			if (k === "enter") {
				const id = row.id
				keepSelection(() => history = history.filter(h => h.id !== id))
			}
			return
		}
		if (menu) {
			menuKey(k)
			return
		}
		if (k === "esc")
			hide()
		else if (k === "left" || k === "right") {
			const to = k === "left" ? 0 : 1
			if (tab !== to) {
				tab = to
				sel = 0
			}
		} else if (k === "up" || k === "down")
			sel = Math.max(0, Math.min(rows.length - 1, sel + (k === "up" ? -1 : 1)))
		else if (k === "m" && shift)
			quiet = !quiet
		else if (tab === 1) {
			if (k === "f" || k === "enter")
				openMenu()
		} else if (row && row.kind === "ask")
			askKey(k)
		else if (row)
			noteKey(k)
	}

	function menuKey(k) {
		const n = menu.items.length
		const hit = menu.items.find(i => i.key !== "" && i.key === k)
		if (hit)
			pick(hit.value)
		else if (k === "up" || k === "down")
			menu = { items: menu.items, now: menu.now, sel: (menu.sel + (k === "up" ? n - 1 : 1)) % n }
		else if (k === "enter")
			pick(menu.items[menu.sel].value)
		else if (k === "esc")
			menu = null
	}

	function askKey(k) {
		if (k === "f" || k === "enter")
			openMenu()
		else if (permChoices(row.app).includes(permLetters[k]))
			setPerm(row.app, permLetters[k])
	}

	function noteKey(k) {
		if (k === "x")
			asking = true
		else if (k === "m" && perm(row.app) !== "off") // запрет снимают только в настройках
			setPerm(row.app, soundOf(row.app) ? "silent" : loud[row.app] || (isOwn(row.app) ? "errors" : "sound"))
		else if (k === "f" && canAct(row)) {
			const n = row
			hide()
			act(n)
		}
	}

	// ago — сколько прошло, коротко.
	function ago(time, now) {
		const min = Math.floor((now - time) / 60000)
		return min < 1 ? "now" : min < 60 ? min + " min" : Math.floor(min / 60) + " h"
	}
}
