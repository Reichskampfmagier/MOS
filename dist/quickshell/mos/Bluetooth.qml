// Низкий заряд наушников, мыши и клавиатуры — уведомлением herald: окно
// bluetooth обычно закрыто. Показания присылает BlueZ, без опроса.
import QtQuick
import Quickshell
import Quickshell.Bluetooth

Scope {
	id: bluetooth

	required property var herald // HeraldModel

	BluetoothModel {
		id: rules
		onWarn: (name, percent) => bluetooth.herald.receive({
			app: "bluetooth", title: name + " · battery " + percent + "%", body: "", desktop: "mos-bluetooth"
		})
	}

	Instantiator {
		model: Bluetooth.devices
		delegate: QtObject {
			id: item
			required property var modelData
			// Заряд — доля от 0 до 1; отключилось — показаний нет.
			readonly property int percent: modelData.connected && modelData.batteryAvailable ? Math.round(modelData.battery * 100) : -1
			function tell() { rules.seen(modelData.address, modelData.name || modelData.address, percent) }
			onPercentChanged: tell()
			Component.onCompleted: tell()
		}
	}
}
