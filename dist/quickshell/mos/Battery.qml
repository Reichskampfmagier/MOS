// Низкий заряд ноутбука — уведомлением herald. Показания присылает UPower,
// без опроса; батареи нет — молчит.
import QtQuick
import Quickshell
import Quickshell.Services.UPower

Scope {
	id: battery

	required property var herald // HeraldModel

	readonly property var device: UPower.displayDevice // все батареи ноутбука вместе
	readonly property bool known: device !== null && device.ready && device.isLaptopBattery && device.isPresent
	readonly property int percent: known ? Math.round(device.percentage * 100) : -1
	readonly property bool draining: UPower.onBattery

	function tell() {
		if (known)
			rules.seen(percent, draining)
	}
	onPercentChanged: tell()
	onDrainingChanged: tell()
	Component.onCompleted: tell()

	BatteryModel {
		id: rules
		onWarn: (percent, urgent) => battery.herald.receive({
			app: "powermenu", title: "battery " + percent + "%", body: "", urgent: urgent, desktop: "mos-powermenu"
		})
	}
}
