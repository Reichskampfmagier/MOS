// Когда предупреждать о заряде ноутбука: на low и на critical, каждый раз
// один за разрядку. Снова — только после зарядки. Показывает — Battery.qml.
import QtQuick

QtObject {
	readonly property int low: 15
	readonly property int critical: 5
	// Настолько выше порога — значит, зарядили, а не показание скачет: gap — если
	// зарядку не видели (спал), plugged — если она идёт сейчас.
	readonly property int gap: 15
	readonly property int plugged: 3

	property bool toldLow: false
	property bool toldCritical: false

	signal warn(int percent, bool urgent)

	// seen — свежие показания: percent — в процентах, onBattery — без зарядки.
	function seen(percent, onBattery) {
		const over = onBattery ? gap : plugged
		if (percent >= low + over)
			toldLow = false
		if (percent >= critical + over)
			toldCritical = false
		if (!onBattery)
			return
		if (percent <= critical && !toldCritical) {
			toldLow = toldCritical = true
			warn(percent, true)
		} else if (percent <= low && !toldLow) {
			toldLow = true
			warn(percent, false)
		}
	}
}
