// Правила напоминания о заряде (BluetoothModel.qml).
import QtQuick
import QtTest
import "../mos"

TestCase {
	id: t
	name: "Bluetooth"
	property var m: null
	property var said: []

	Component { id: comp; BluetoothModel { onWarn: (name, percent) => t.said.push(name + percent) } }

	function init() { said = []; m = createTemporaryObject(comp, t) }
	function seen(...values) { for (const v of values) m.seen("AA", "Keys", v) }

	function test_once_until_charged() {
		seen(80, 16); compare(said.length, 0)
		seen(15, 14, 9); compare(said.join(), "Keys15")
		seen(-1, 9, 20, 15); compare(said.length, 1, "отключилось и подключилось или скачет — не повторяем")
		seen(90, 15); compare(said.join(), "Keys15,Keys15")
	}
	function test_each_device() {
		seen(5); m.seen("BB", "Ears", 5)
		compare(said.join(), "Keys5,Ears5")
	}
}
