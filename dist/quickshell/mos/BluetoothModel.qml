// Когда напоминать о заряде устройств Bluetooth: один раз, когда он опустился до
// low, и снова — только после зарядки (выше charged). Показывает — Bluetooth.qml.
import QtQuick

QtObject {
	readonly property int low: 15 // тот же порог, что в окне (lowBattery в internal/wifi/bttab.go)
	readonly property int charged: 30 // заряд, которому верим, что устройство зарядили, а не показание скачет

	property var told: ({}) // адрес → уже напомнили

	signal warn(string name, int percent)

	// seen — свежие показания: percent — в процентах, меньше нуля — не сообщает.
	function seen(address, name, percent) {
		if (percent < 0)
			return
		if (percent >= charged)
			delete told[address]
		else if (percent <= low && !told[address]) {
			told[address] = true
			warn(name, percent)
		}
	}
}
