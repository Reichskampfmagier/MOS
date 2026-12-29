package wifi

import "mos/internal/radio"

// rfkill — блокировка одного модуля (internal/radio).
type rfkill = radio.State

// readRfkill — блокировки всех модулей Wi-Fi: имя модуля (phy0) → блокировка.
func readRfkill() map[string]rfkill { return radio.Read("ieee80211") }
