// Блокировка экрана на время перерыва eye-saver (EyeSaver.qml); что на
// экране нарисовано — face у него. Охрана neugier-guard экран не
// закрывает: у неё свои невидимые окна (NeugierGuard.qml). Блокировку она
// берёт, только пока нет ни одного монитора (blind), то есть невидимо.
//
// Держит блокировку sway: ввод не проходит никуда, сочетания не работают,
// новый монитор появляется закрытым, а quickshell упал — экран остаётся
// закрытым, пока новый запуск не возьмёт блокировку и не снимет её сам.
//
// Экран уже закрыл кто-то другой (swaylock) — sway отказывает; просим
// снова, пока не дадут.
import QtQuick
import Quickshell
import Quickshell.Wayland

Scope {
	id: lock

	required property var eye
	required property var guard

	// secure — блокировка взялась: на всех экранах уже лицо, а не окна.
	readonly property bool secure: session.locked && session.secure

	readonly property bool wanted: eye.locked || guard.blind
	onWantedChanged: session.locked = wanted
	Component.onCompleted: session.locked = wanted

	Timer {
		interval: 250
		repeat: true
		running: lock.wanted && !session.locked
		onTriggered: session.locked = true
	}

	WlSessionLock {
		id: session

		WlSessionLockSurface {
			color: Theme.bg

			Loader {
				anchors.fill: parent
				focus: true
				sourceComponent: lock.eye.locked ? lock.eye.face : null
			}
		}
	}
}
