// Графический слой MOS на quickshell: один процесс на весь сеанс
// (служба mos-shell): круговое меню раскладок и помощники intrusive —
// перерывы eye-saver (рамка и блокировка экрана), sleep-saver (рамка,
// ужелтение экрана, принудительное меню выключения) и охрана neugier-guard
// (рамка и невидимые окна, которые забирают ввод);
// закрытие окон щелчком (ctrl+win+q); состояние архива arkancrypt (win+a);
// уведомления herald (win+n), среди них — низкий заряд ноутбука и устройств Bluetooth; окна меню launch (win+d), clip (win+v) и passbase (win+p), круг со столбцами строки в кармане (win+ctrl+v);
// окно пароля gatekeeper.
//
// Файлы конфига не отслеживаются: иначе quickshell перечитывает их прямо
// посреди обновления пакета, пока pacman подменяет файлы, и падает на
// недописанном («EyeSaver is not a type»). Новая версия берётся после
// systemctl --user restart mos-shell (об этом пишет установщик).
import QtQuick
import Quickshell
import Quickshell.Io

ShellRoot {
	settings.watchFiles: false

	LayoutMenu {}
	KillMode {}
	ArkanStatus {}
	RecordSign { id: recordSign }
	Herald {
		id: herald
		recording: recordSign.recorded.length > 0
		// После перезапуска охрана взводится не сразу: пока не ясно — как под ней.
		guarded: neugierGuard.armed || !neugierGuard.ready
	}
	HeraldServer { model: herald.model }
	Bluetooth { herald: herald.model }
	Battery { herald: herald.model }
	Menus {
		id: menus
		focusedScreen: herald.focusedScreen
		guarded: herald.guarded || gatekeeper.open // набирают пароль — меню не открываются
		onOpened: {
			herald.model.hide()
			pocketMenu.finish(false)
		}
	}
	PocketMenu {
		id: pocketMenu
		focusedScreen: herald.focusedScreen
		guarded: menus.guarded
		onOpened: {
			herald.model.hide()
			menus.hide()
		}
	}
	Connections { // окно с вводом на экране одно
		target: herald.model
		function onOpenChanged() {
			if (herald.model.open && gatekeeper.open)
				herald.model.hide()
			else if (herald.model.open)
				menus.hide()
		}
	}
	Gatekeeper {
		id: gatekeeper
		focusedScreen: herald.focusedScreen
		held: herald.guarded || eyeSaver.locked
		onOpenChanged: if (open) herald.model.hide()
	}
	EyeSaver { id: eyeSaver; guarded: neugierGuard.armed; secure: screenLock.secure }
	SleepSaver { guarded: neugierGuard.armed }
	NeugierGuard { id: neugierGuard; covered: eyeSaver.locked; secure: screenLock.secure }
	ScreenLock { id: screenLock; eye: eyeSaver; guard: neugierGuard }

	// win+q — общая клавиша intrusive: охрана взведена — авторизация,
	// иначе перерыв eye-saver.
	IpcHandler {
		target: "intrusive"
		function winq(): void {
			console.info("win+q")
			if (!neugierGuard.auth())
				eyeSaver.lock()
		}
		function arm(): void {
			console.info("win+alt+q")
			neugierGuard.armNow()
		}
	}
}
