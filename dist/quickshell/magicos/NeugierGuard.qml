// neugier-guard — охрана (утилита intrusive, третья вкладка).
//
//   - ПК простаивает дольше arm after — охрана взведена: красная рамка по
//     краям всех экранов, ровная (в тихом режиме, silent, рамки нет). Экран
//     не гаснет и не закрывается, окна видны как были, но ввод до них не
//     доходит: его забирают прозрачные окна на всех экранах, и сочетания
//     sway при них не работают (ShortcutInhibitor).
//   - За ПК сели (клавиатура, мышь) — окно ожидания (wait): рамка мигает
//     (требует внимания), и за это время нужно нажать win+q — откроется
//     меню авторизации. Не нажали — молча выход из сессии (powermenu
//     --logout). На экране об этом ни слова, и подсказки нет: чужой не
//     должен понять, что происходит (решение автора).
//   - Окно ожидания начинается с первого ввода и после сна (сигнал logind
//     взводит охрану), и после перерыва eye-saver, который застал охрану
//     взведённой, и после перезапуска quickshell.
//   - Меню авторизации (GuardMenu.qml): пароль системы, его проверяет PAM
//     (/etc/pam.d/magicos-guard — как system-auth), за authFor секунд и
//     tries попыток; не успели или обе неверные — выход. Попыток две:
//     неверные считает pam_faillock (три подряд — вход заблокирован на 10
//     минут), и чужой не должен успеть заблокировать его хозяину.
//   - Снимает охрану только верный пароль. PAM сломался, завис или говорит,
//     что вход заблокирован, — меню показывает причину и ждёт пароль уже без
//     срока. Это не попытки. Выход не удался (идёт обновление) — охрана
//     стоит дальше, причину покажет меню. Выключили охрану, испортили
//     intrusive.json — взведённая остаётся взведённой.
//   - Под перерывом eye-saver сроки стоят.
//   - Нет ни одного монитора (единственный выключили, выдернули кабель) —
//     окнам охраны появиться негде, и набранное вслепую дошло бы до окон.
//     Пока его нет, ввод держит блокировка сеанса (blind, ScreenLock.qml);
//     монитор вернулся — она снимается, и на экране всё как было.
//   - Пока охрана взведена, eye-saver не считает работу (отсчёт с нуля), а
//     forced powermenu у sleep-saver не показывается — только после снятия;
//     idle logout работает (shell.qml передаёт им guard.armed).
//
// win+q — общая клавиша: охрана взведена — авторизация, иначе перерыв
// eye-saver (shell.qml, ipc intrusive winq). win+alt+q — взвести охрану
// вручную, сразу (ipc intrusive arm); за ПК «сели» — с первого ввода после
// секунды тишины, так что отпустить клавиши можно спокойно.
//
// Видео, которое не даёт гаснуть экрану, простоем не считается. А «за ПК
// сели» — только настоящий ввод: блокировка простоя, включившаяся после
// взвода (заиграло видео), охрану не будит. Простой — через IdleWatch (IdleMonitor не
// подхватывает новый timeout).
//
// Состояние — $XDG_RUNTIME_DIR/magicos-neugier-guard.json: при каждой
// перемене и раз в 5 секунд («я жив» для intrusive). Из него же охрана
// восстанавливается после перезапуска quickshell.
import QtQuick
import Quickshell
import Quickshell.Io
import Quickshell.Wayland
import Quickshell.I3
import Quickshell.Services.Pam

Scope {
	id: guard

	// --- Настройки (секунды; как defaults() в cmd/intrusive). ---

	readonly property var ng: Intrusive.neugierGuard
	readonly property bool enabled: ng.enabled === true // по умолчанию выключена
	readonly property int armAfter: ng.armAfter > 0 ? ng.armAfter : 20 * 60
	readonly property bool silent: ng.silent === true
	readonly property int wait: ng.wait > 0 ? ng.wait : 10

	readonly property int authFor: 30 // секунд на пароль в меню

	// keyQ — клавиша Q по месту (код xkb = evdev KEY_Q 16 + 8): win+q на
	// любой раскладке.
	readonly property int keyQ: 24
	readonly property int keySpace: 65 // пробел: KEY_SPACE 57 + 8
	readonly property int tries: 2

	// --- Что с экраном (задаёт shell.qml). ---

	property bool covered: false // на экране перерыв eye-saver: он закрыт

	property bool secure: false  // блокировка сеанса взялась (ScreenLock.qml)

	// --- Состояние. ---

	property bool armed: false   // взведена
	property bool waiting: false // за ПК сели: ждём win+q
	property bool blind: false   // мониторов нет: ввод держит блокировка сеанса
	property bool leaving: false // выходим из сессии
	property var failed: null    // выход не удался: что сказал powermenu (строки)
	property bool timed: false   // срок (окна ожидания или меню) идёт
	property real left: 0        // сколько от него осталось, мс
	property bool blinkOn: true
	property real armedAt: 0     // мс: с какого момента никого нет (для «away … min»)
	property real quietUntil: 0  // мс: до этого ввод не считается (пробуждение)

	// Меню авторизации.
	property bool authOpen: false
	property int triesLeft: tries
	property string typed: ""
	property string phase: ""     // "", checking, wrong, again, passed, timeout, denied (GuardMenu)
	property string reason: ""    // again: коротко, почему пароль нужен ещё раз
	property var notes: []        // что сказали PAM или powermenu — под меню, целиком
	property bool caps: false     // Caps Lock: видно по набранной букве
	property real picked: 0
	property real now: Date.now()

	// Экран с меню: тот, где был фокус; пропал — любой из оставшихся.
	property string menuName: ""
	readonly property var menuScreen: Quickshell.screens.find(s => s.name === menuName) || Quickshell.screens[0] || null

	// Раскладка в меню. Сочетания sway в меню не работают, и обычный
	// win+space тоже, поэтому меню само открывается на первой раскладке
	// (пароли обычно латиницей), win+space переключает её здесь же, а
	// после верного пароля возвращается прежняя.
	property string layoutName: ""
	property int layoutIndex: 0
	property int layoutBefore: -1 // раскладка до меню; -1 — ещё не узнали
	property bool rememberLayout: false

	// armNow — win+alt+q: взвести сразу, не дожидаясь простоя. Только у
	// включённой охраны; уже взведённую не трогает.
	function armNow() {
		if (enabled && !armed)
			arm(Date.now())
	}

	function arm(since) {
		console.info("neugier-guard: armed")
		armedAt = since
		armed = true
	}

	// rest — ждать сначала (сон): взвести, если не взведена, окно ожидания
	// и меню убрать. Окно начнётся с первого ввода.
	function rest() {
		if (!armed)
			arm(Date.now())
		waiting = false
		if (typing) {
			typed = ""
			authOpen = false
		}
	}

	// touched — за ПК сели: окно ожидания.
	function touched() {
		if (!armed || waiting || authOpen || leaving || covered || Date.now() < quietUntil)
			return
		console.info("neugier-guard: activity, waiting for win+q")
		blinkOn = true
		term(wait)
		waiting = true
	}

	// term — новый срок, секунды.
	function term(s) {
		left = s * 1000
		timed = true
		clock.restart()
	}

	// Без мониторов Qt держит один ненастоящий, без имени.
	readonly property bool noScreens: !Quickshell.screens.some(s => s.name !== "")
	readonly property bool needBlind: armed && noScreens
	onNeedBlindChanged: if (needBlind) blind = true

	// Монитор вернулся: окна охраны на нём уже есть — блокировку снять.
	// Снимать можно только взятую (secure): после сбоя quickshell sway держит
	// прежнюю, и её сначала надо взять снова.
	Timer {
		interval: 100
		running: guard.blind && !guard.noScreens && guard.secure
		onTriggered: guard.blind = false
	}

	// auth — win+q, пока охрана взведена: меню авторизации, отсчёт окна
	// ожидания останавливается. false — охрана не взведена: win+q не наш.
	function auth() {
		if (!armed)
			return false
		if (!authOpen && !covered && !leaving)
			openMenu()
		return true
	}

	function openMenu() {
		console.info("neugier-guard: auth menu")
		const m = I3.focusedMonitor
		menuName = m ? m.name : ""
		now = picked = Date.now()
		triesLeft = tries
		typed = phase = reason = ""
		notes = []
		caps = false
		term(authFor)
		authOpen = true // до waiting: монитор простоя выключается раньше
		waiting = false
		if (layoutBefore < 0)
			rememberLayout = true
		layout("") // узнать прежнюю, потом — первая (layoutRead)
		if (failed)
			again("logout failed", failed)
		failed = null
	}

	// typing — в меню можно набирать: не проверяем и не закрываемся.
	readonly property bool typing: authOpen && (phase === "" || phase === "wrong" || phase === "again")

	function submit() {
		if (typed === "" || !typing)
			return
		notes = []
		phase = "checking"
		checkLimit.restart()
		if (!pam.start())
			again("can't check the password", [])
	}

	// verdict — ответ PAM. Промах — только простое «нет»: внутренняя ошибка
	// и отказ с объяснением (вход заблокирован: pam_faillock) — не попытки.
	function verdict(result) {
		if (phase !== "checking")
			return // проверку уже бросили
		checkLimit.stop()
		typed = ""
		if (result === PamResult.Success)
			finish("passed")
		else if (result === PamResult.Error)
			again("can't check the password", notes)
		else if (notes.length > 0 || result !== PamResult.Failed)
			again("password not accepted", notes)
		else
			wrong()
	}

	// wrong — пароль не принят: ещё попытка или выход (секунду видно,
	// почему).
	function wrong() {
		triesLeft--
		if (triesLeft <= 0) {
			finish("denied")
			return
		}
		if (!timed)
			term(authFor)
		phase = "wrong"
	}

	// again — дело не в пароле: показать причину и ждать его снова, без
	// срока.
	function again(why, lines) {
		console.info("neugier-guard: " + why)
		checkLimit.stop()
		reason = why
		notes = lines
		timed = false
		typed = ""
		picked = Date.now()
		phase = "again"
	}

	// finish — меню секунду показывает итог (passed, timeout, denied), потом
	// закрывается или выходит из сессии (hold).
	function finish(p) {
		timed = false
		phase = p
		hold.restart()
	}

	Timer {
		id: hold
		interval: 1000
		onTriggered: guard.phase === "passed" ? guard.passed() : guard.fail()
	}

	// PAM завис — бросить проверку: меню не должно ждать вечно. С запасом:
	// в /etc/pam.d/magicos-guard может стоять и отпечаток пальца.
	Timer {
		id: checkLimit
		interval: 60000
		onTriggered: {
			guard.again("password check timed out", [])
			pam.abort()
		}
	}

	// layout — команда sway для раскладки ("" — только узнать), потом —
	// какая раскладка стала (layoutRead). Аргументы — только наши
	// постоянные и числа.
	function layout(arg) {
		const set = arg === "" ? "" : "swaymsg input type:keyboard xkb_switch_layout " + arg + " >/dev/null; "
		layoutProc.command = ["sh", "-c", set + "swaymsg -r -t get_inputs"]
		layoutProc.running = true
	}

	function layoutRead(text) {
		let kb = null
		try {
			kb = JSON.parse(text).find(i => i.type === "keyboard" && (i.xkb_layout_names || []).length > 0)
		} catch (e) {
		}
		if (!kb)
			return
		const idx = kb.xkb_active_layout_index
		layoutIndex = idx
		layoutName = kb.xkb_layout_names[idx] || ""
		if (rememberLayout) {
			rememberLayout = false
			layoutBefore = idx
			if (idx !== 0)
				layout("0")
		}
	}

	Process {
		id: layoutProc
		stdout: StdioCollector { onStreamFinished: guard.layoutRead(text) }
	}

	// layoutShort — раскладка коротко: «EurKEY (US)» — US, «Russian» — RU.
	function layoutShort(name) {
		const m = name.match(/\(([^)]+)\)/)
		return (m ? m[1] : name.slice(0, 2)).toUpperCase()
	}

	// passed — пароль верный и итог показан: охрана снята,
	// раскладка — прежняя. Другого пути снять её нет.
	function passed() {
		console.info("neugier-guard: disarmed")
		const before = layoutBefore
		layoutBefore = -1
		blind = armed = waiting = authOpen = false
		typed = phase = ""
		notes = []
		if (before > 0)
			layout(String(before))
	}

	// pressed — клавиша, пока охрана взведена: в меню — туда, win+q — меню,
	// любая другая — за ПК сели.
	function pressed(e) {
		if (authOpen) {
			key(e)
			return
		}
		e.accepted = true // набранное — никуда, кроме win+q
		const q = e.nativeScanCode === keyQ || e.key === Qt.Key_Q || e.key === 0x419 // 0x419 — «й»
		if ((e.modifiers & Qt.MetaModifier) && q)
			auth()
		else if (Date.now() - armedAt > 1000) // первую секунду отпускают win+alt+q
			touched()
	}

	// key — клавиша в меню: буквы — в поле, Backspace стирает знак, с
	// Ctrl или Alt — всё, Esc — всё поле, Enter — проверить, win+space —
	// другая раскладка.
	function key(e) {
		e.accepted = true
		if (!typing)
			return
		if ((e.modifiers & Qt.MetaModifier) && (e.key === Qt.Key_Space || e.nativeScanCode === keySpace)) {
			layout("next")
			return
		}
		if (e.modifiers & Qt.MetaModifier)
			return // прочие сочетания с win — не в поле
		const mods = e.modifiers & (Qt.ControlModifier | Qt.AltModifier)
		if (e.key === Qt.Key_Return || e.key === Qt.Key_Enter) {
			submit()
			return
		}
		if (e.key === Qt.Key_Backspace)
			typed = mods ? "" : typed.slice(0, -1)
		else if (e.key === Qt.Key_Escape)
			typed = ""
		else if (e.text.length > 0 && !mods && e.text.charCodeAt(0) >= 32) {
			typed += e.text
			// Caps Lock: буква заглавная без Shift или строчная с Shift.
			const up = e.text.toUpperCase(), low = e.text.toLowerCase()
			if (up !== low)
				caps = (e.text === up) !== !!(e.modifiers & Qt.ShiftModifier)
		}
	}

	// --- Выход из сессии: не успели или пароль не приняли. ---

	// Охрана стоит до самого конца сеанса. Не вышло — стоит и дальше, и
	// снова нужен пароль: причина — в меню, открыто оно или нет.
	function fail() {
		console.info("neugier-guard: logout")
		leaving = true
		logout.running = true
		logoutLimit.restart()
	}

	function stuck(why) {
		if (!leaving)
			return
		console.info("neugier-guard: logout failed " + why)
		logoutLimit.stop()
		leaving = false
		failed = why === "" ? [] : [why]
		if (!authOpen)
			return // молча: покажет меню, когда его откроют
		triesLeft = tries
		again("logout failed", failed)
		failed = null
	}

	Process {
		id: logout
		command: ["/usr/bin/powermenu", "--logout"]
		stderr: StdioCollector { id: logoutText }
		// Текст ошибки — без цветов терминала; дочитать его — после выхода.
		onExited: code => {
			if (code !== 0)
				Qt.callLater(() => guard.stuck(logoutText.text.replace(/\x1b\[[0-9;]*m/g, "").trim()))
		}
	}

	// powermenu завис или не запустился, или сессия не кончается.
	Timer {
		id: logoutLimit
		interval: 30000
		onTriggered: guard.stuck("the session is still open")
	}

	// --- Простой и ввод. ---

	// Взвести: простой дольше arm after, видео простоем не считается.
	IdleWatch {
		enabled: guard.enabled && !guard.armed
		timeout: guard.armAfter
		respectInhibitors: true // видео не даёт гаснуть экрану — значит, смотрят
		onIsIdleChanged: if (isIdle && !guard.armed) guard.arm(Date.now() - guard.armAfter * 1000)
	}

	// За ПК сели — только настоящий ввод (клавиатура, мышь). Монитор с
	// блокировками для этого не годится: sway (wlroots) сообщает «простой
	// кончился» и тогда, когда кто-то просто включил блокировку простоя —
	// заиграло видео, приложение не даёт гаснуть экрану. Из-за этого
	// охрана выходила из сессии, хотя к ПК никто не подходил.
	//
	// Простой в секунду: монитор сначала становится idle (ввода нет), и
	// только переход idle → не idle — это ввод.
	property bool inputIdle: false
	IdleWatch {
		enabled: guard.armed && !guard.waiting && !guard.authOpen
		timeout: 1
		respectInhibitors: false
		onIsIdleChanged: {
			if (isIdle)
				guard.inputIdle = true
			else if (guard.inputIdle && enabled)
				guard.touched()
		}
		onEnabledChanged: guard.inputIdle = false
	}

	PamContext {
		id: pam
		config: "magicos-guard"
		onPamMessage: {
			if (responseRequired) {
				respond(guard.typed)
				guard.typed = ""
			} else if (message.trim() !== "") {
				guard.notes = guard.notes.concat([message.trim()])
			}
		}
		onCompleted: result => guard.verdict(result) // приходит и после error
	}

	// Срок и мигание: рамка — четверть секунды горит, четверть — нет, место
	// ввода — чаще. Срок идёт не по часам, а по прошедшему времени: перевод
	// часов и сон его не трогают. Под перерывом eye-saver срок стоит.
	ElapsedTimer { id: clock }
	Timer {
		interval: guard.waiting ? Theme.alertHalf : 50
		running: guard.waiting || guard.authOpen
		repeat: true
		onTriggered: guard.tick(clock.restartMs())
	}

	function tick(ms) {
		now = Date.now()
		blinkOn = !waiting || !blinkOn
		if (!timed || covered)
			return
		left = Math.max(left - ms, 0)
		if (left > 0)
			return
		if (waiting) {
			waiting = timed = false
			fail()
		} else if (typing) {
			finish("timeout")
		}
	}

	// --- Сон. ---

	// Перед сном охрана взводится. logind об этом предупреждает
	// (PrepareForSleep) и ждёт тех, кто держит отсрочку: держим её, пока
	// окна охраны не появились. Не успели — взведёт такой же сигнал после
	// пробуждения.
	readonly property bool sleepWatch: enabled || armed
	property bool sleepReady: false // взведена: можно засыпать

	readonly property bool sleepHold: sleepWatch && !sleepReady
	onSleepHoldChanged: holdProc.running = sleepHold
	onSleepWatchChanged: sleepProc.running = sleepWatch

	function sleepSignal(starts) {
		if (!sleepWatch)
			return
		rest()
		// Экран загорается не сразу, а разбудили, скорее всего, клавишей.
		quietUntil = starts ? 0 : Date.now() + 5000
		if (!starts)
			sleepReady = false
		else
			sleepLimit.restart()
	}

	Timer {
		id: sleepLimit
		interval: 300
		onTriggered: guard.sleepReady = true
	}

	Process {
		id: sleepProc
		command: ["gdbus", "monitor", "--system", "--dest", "org.freedesktop.login1", "--object-path", "/org/freedesktop/login1"]
		stdout: SplitParser {
			onRead: line => {
				const m = line.match(/\.PrepareForSleep \((true|false),?\)/)
				if (m)
					guard.sleepSignal(m[1] === "true")
			}
		}
	}

	Process {
		id: holdProc
		command: ["systemd-inhibit", "--what=sleep", "--mode=delay", "--who=MagicOS", "--why=neugier-guard arms before sleep", "sleep", "infinity"]
	}

	// --- Окна охраны. ---

	// Прозрачное окно на каждом экране: рамка, меню и весь ввод. Набрать
	// что-то или щёлкнуть нельзя, сочетания sway не работают. Клавиатуру sway
	// даёт одному из них, поэтому клавиши все отдают в одно место (pressed).
	Variants {
		model: Quickshell.screens

		PanelWindow {
			id: grab
			required property var modelData
			screen: modelData
			visible: guard.armed
			color: "transparent"
			anchors { top: true; bottom: true; left: true; right: true }
			exclusionMode: ExclusionMode.Ignore
			WlrLayershell.layer: WlrLayer.Overlay // поверх всего, и полноэкранного тоже
			WlrLayershell.keyboardFocus: WlrKeyboardFocus.Exclusive
			WlrLayershell.namespace: "magicos-neugier-guard"

			ShortcutInhibitor { window: grab; enabled: grab.visible }

			Item {
				anchors.fill: parent
				focus: true
				Keys.onPressed: e => guard.pressed(e)
			}
			// Движение видит монитор простоя: окно под неподвижной мышью тоже
			// получает от неё событие, когда появляется.
			MouseArea {
				anchors.fill: parent
				acceptedButtons: Qt.AllButtons
				onPressed: guard.touched()
				onWheel: guard.touched()
			}
			Frame {}
			Auth {
				anchors.centerIn: parent
				visible: guard.authOpen && grab.modelData === guard.menuScreen
				room: grab.width * 0.8
			}
		}
	}

	// Рамка: взведена — ровная, окно ожидания — мигает.
	component Frame: Rectangle {
		anchors.fill: parent
		visible: !guard.silent && (!guard.waiting || guard.blinkOn)
		color: "transparent"
		border.color: Theme.alert
		// Толщина — как у рамок eye-saver и sleep-saver.
		border.width: Math.max(3, Math.round(Math.min(width, height) / 270))
	}

	// Строка под меню.
	component Line: Rectangle {
		id: row
		property real room: 0 // предел ширины
		property alias text: label.text
		property alias tone: label.color
		anchors.horizontalCenter: parent ? parent.horizontalCenter : undefined
		color: Theme.bg
		width: label.width + 2 * Theme.fontPoint
		height: label.height + Theme.fontPoint / 2

		Text {
			id: label
			anchors.centerIn: parent
			width: Math.min(implicitWidth, row.room)
			wrapMode: Text.Wrap
			horizontalAlignment: Text.AlignHCenter
			textFormat: Text.PlainText
			font.family: "monospace"
			font.pointSize: Theme.fontPoint
			color: Theme.gray1
		}
	}

	// Меню авторизации; под ним — что сказали PAM и powermenu. Заливка — только
	// под строками: вокруг видны окна.
	component Auth: Column {
		id: view
		property real room: 0 // ширина для длинных строк
		spacing: Theme.fontPoint

		// Меню — отдельным файлом через Loader: ошибка в нём не оставит
		// охрану без поля пароля.
		Loader {
			id: menu
			anchors.horizontalCenter: parent.horizontalCenter
			source: "GuardMenu.qml"
			onLoaded: item.guard = guard
		}
		Line {
			room: view.room
			visible: menu.status === Loader.Error
			text: "password  " + (guard.typed.length > 0 ? Theme.glyphSecret.repeat(guard.typed.length) : guard.reason || guard.phase)
			tone: Theme.gray3
		}
		Repeater {
			model: guard.notes
			Line {
				room: view.room
				required property string modelData
				text: modelData
				tone: Theme.gray2
			}
		}
		Line {
			room: view.room
			visible: guard.phase === "again" || menu.status === Loader.Error
			text: "ctrl+alt+F2 console"
		}
	}

	// --- Состояние: для intrusive и для себя после перезапуска. ---

	FileView {
		id: stateFile
		path: Quickshell.env("XDG_RUNTIME_DIR") + "/magicos-neugier-guard.json"
		printErrors: false
		blockLoading: true
		blockWrites: true // упадём сразу после взвода — он уже записан
		atomicWrites: true
	}

	// session — чьё состояние: адрес sway, свой у каждого запуска. Файл
	// может пережить выход (на tty2 остались — папка сеанса жива), и новый
	// вход не должен оказаться запертым прошлым.
	readonly property string session: Quickshell.env("SWAYSOCK") || ""
	property bool ready: false // состояние прочитано: можно писать
	property bool wasBlind: false // упали без мониторов: блокировка осталась у sway

	readonly property string saveKey: [enabled, armed, blind, waiting, authOpen, timed].join()
	onSaveKeyChanged: save()

	function save() {
		if (!ready)
			return
		stateFile.setText(JSON.stringify({
			at: Date.now(),
			session: session,
			enabled: enabled,
			armed: armed,
			armedAt: armedAt,
			blind: blind,
			waiting: waiting,
			auth: authOpen,
			deadline: timed ? Math.round(Date.now() + left) : 0
		}))
	}

	Timer {
		interval: 5000
		running: guard.ready
		repeat: true
		onTriggered: {
			guard.save()
			// Помощники сна упали — поднять.
			if (guard.sleepWatch && !sleepProc.running)
				sleepProc.running = true
			if (guard.sleepHold && !holdProc.running)
				holdProc.running = true
		}
	}

	// Была взведена, когда quickshell упал или его перезапустили, —
	// взводится снова. Но сначала — жив ли тот sway: служба прошлого
	// сеанса запускается и при новом, со старым адресом, и заперла бы его.
	Component.onCompleted: {
		let s = null
		try {
			s = JSON.parse(stateFile.text())
		} catch (e) {
		}
		if (s && s.armed && s.session === session) {
			armedAt = s.armedAt || Date.now()
			wasBlind = s.blind === true
			alive.running = true
		} else {
			ready = true
			save()
		}
	}

	Process {
		id: alive
		command: ["timeout", "5", "swaymsg", "-t", "get_version"]
		onExited: code => {
			if (code !== 1) { // 1 — swaymsg не нашёл sway
				console.info("neugier-guard: armed again after a restart")
				guard.armed = true
				guard.blind = guard.blind || guard.wasBlind
			}
			guard.ready = true
			guard.save()
		}
	}
}
