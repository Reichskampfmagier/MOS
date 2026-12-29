// Правила предупреждения о заряде ноутбука (BatteryModel.qml).
import QtQuick
import QtTest
import "../mos"

TestCase {
	id: t
	name: "Battery"
	property var m: null
	property var said: []

	Component { id: comp; BatteryModel { onWarn: (percent, urgent) => t.said.push(percent + (urgent ? "!" : "")) } }

	function init() { said = []; m = createTemporaryObject(comp, t) }
	function drain(...values) { for (const v of values) m.seen(v, true) }

	function test_each_threshold_once() {
		drain(80, 16, 15, 14, 6, 5, 4); compare(said.join(), "15,5!")
	}
	function test_silent_while_charging() {
		m.seen(4, false); m.seen(12, false); compare(said.length, 0)
		drain(12); compare(said.join(), "12", "отключили от сети недозаряженным")
	}
	function test_again_only_after_charging() {
		drain(15); m.seen(15, false); drain(15, 17, 15); compare(said.length, 1)
		m.seen(60, false); drain(15); compare(said.length, 2)
	}
	function test_started_almost_empty() { drain(3, 2); compare(said.join(), "3!", "одно, а не два сразу") }
	function test_partial_charge() {
		drain(15, 5); m.seen(10, false); drain(9, 5); compare(said.join(), "15,5!,5!")
		m.seen(18, false); drain(17, 15, 5); compare(said.join(), "15,5!,5!,15,5!")
	}
	function test_critical_again() { drain(5); m.seen(22, false); drain(14, 5); compare(said.join(), "5!,14,5!") }
}
