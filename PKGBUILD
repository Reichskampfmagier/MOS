# MOS — набор утилит поверх Arch Linux в одном стиле.
# Собирается прямо из этого репозитория: makepkg -si
pkgname=mos
pkgver=r57.f8fe488
pkgrel=1
pkgdesc='MOS utilities on top of Arch Linux: login screen, clock, mnt, wifi, powermenu, layouttool, monitortool, intrusive, map, launch, clip, volume, bluetooth, screenspy, superfetch, disktool, defapp, ex, arkancrypt, lagezentrum, passbase, herald'
arch=('x86_64')
license=('GPL-3.0-only' 'CC-BY-4.0') # MOS — GPL-3.0; база стран DB-IP (её качает geoip-update) — CC BY 4.0
depends=(
	'mos-keyring'                                             # ключ подписи пакетов MOS для pacman
	'systemd'                                                     # всё: службы, resolved
	'iwd' 'polkit'                                                # wifi, powermenu
	'bluez'                                                       # wifi: вкладка bluetooth (служба bluetooth); звук в наушники — pipewire-audio
	'pacman-contrib'                                              # powermenu: checkupdates; disktool: paccache
	'wireguard-tools' 'iptables'                                  # wifi: vpn
	'systemd-resolvconf'                                          # wifi: vpn — DNS подключения wg-quick задаёт командой resolvconf, без неё туннель не поднимается
	'udisks2' 'util-linux'                                        # mnt
	'upower'                                                      # графический слой: заряд ноутбука
	'btrfs-progs'                                                 # arkancrypt: btrfs внутри архива (mkfs.btrfs у udisks2)
	'cryptsetup' 'tar' 'zstd'                                     # arkancrypt: пароль и ключ восстановления, бэкап
	'kitty' 'sway' 'fontconfig' 'pipewire-audio' 'sound-theme-freedesktop' # clock, herald (pw-play); kitty — и map (графика kitty), и компактный терминал
	'superfile'                                                   # проводник (win+e)
	'xdg-utils'                                                   # minicommander: F открывает файл (xdg-open)
	'xorg-xwayland'                                               # программы только для X11 (Steam и др.): sway запускает их через Xwayland
	'xdg-desktop-portal-wlr' 'xdg-desktop-portal-gtk'             # порталы: показ экрана в звонках и окно выбора файлов; кто за что отвечает — sway-portals.conf из пакета sway
	'xkeyboard-config'                                            # layouttool: список раскладок
	'greetd' 'cage'                                               # экран входа: greetd, в нём cage и kitty с greeter
	'quickshell'                                                  # графический слой: круговое меню раскладок, рамки и блокировка intrusive, уведомления herald, окно пароля gatekeeper
	'ddcutil'                                                     # monitortool: яркость внешних мониторов (DDC/CI)
	'wlsunset'                                                    # intrusive: ужелтение экрана (night light в sleep-saver)
	'pipewire-pulse' 'libpulse' 'wireplumber'                     # volume: pactl и parec, wpctl
	'pipewire-jack'                                               # ffmpeg (screenspy) просит jack: без этого pacman берёт jack2, а он конфликтует с PipeWire
	'gpu-screen-recorder' 'grim' 'slurp' 'wl-clipboard' 'swappy'  # screenspy: повтор и запись, скриншоты, буфер, редактор
	'cliphist'                                                    # clip: история буфера обмена
	'libnotify' 'xdg-user-dirs' 'glib2'                           # screenspy: уведомления, папки XDG, корзина (gio trash)
	'dmidecode'                                                     # superfetch: планки памяти (только с root, через pkexec)
	'neovim>=0.13.0'                                              # lagezentrum: встроенный редактор (версия — из репозиториев Arch, на ней проверено)
	'yay'                                                         # помощник AUR: yay-bin из репозитория MOS (собранный из AUR yay тоже подходит)
)
optdepends=('networkmanager: everything except Wi-Fi and WireGuard VPN (wired, bridges, other VPNs)')
makedepends=('go' 'git')
backup=('etc/iwd/main.conf' 'etc/pam.d/mos-guard')
# Прежнее имя пакета — magicos: pacman -Syu сам предлагает заменить его на mos.
replaces=('magicos')
conflicts=('magicos')
install=mos.install

pkgver() {
	cd "$startdir"
	printf 'r%s.%s' "$(git rev-list --count HEAD)" "$(git rev-parse --short=7 HEAD)"
}

build() {
	cd "$startdir"
	# Как велят правила Arch для Go: PIE, без путей сборки, модули — только как в go.sum.
	export CGO_CPPFLAGS="$CPPFLAGS" CGO_CFLAGS="$CFLAGS" CGO_CXXFLAGS="$CXXFLAGS" CGO_LDFLAGS="$LDFLAGS"
	export GOFLAGS='-buildmode=pie -trimpath -mod=readonly -modcacherw'
	for c in greeter clock clockd mnt wifi wifi-pass vpn-conf geoip-update powermenu power-conf layouttool monitortool intrusive map launch clip volume screenspy superfetch superfetch-helper disktool disktool-helper defapp aliastool minicommander arkancrypt gatekeeper lagezentrum passbase; do
		go build -o "$srcdir/bin/$c" "./cmd/$c"
	done
}

check() {
	cd "$startdir"
	# Не ./...: makepkg кладёт src/ и pkg/ в этот же каталог, Go в них не нужен.
	# MOS_BUILD: тесты на скорость только пишут время — сборка не зависит от того, чем занят компьютер.
	MOS_BUILD=1 go test ./cmd/... ./internal/...
}

package() {
	cd "$startdir"

	# Лицензия и условия автора (NOTICE): получатель пакета на GitHub может и не зайти.
	install -Dm644 -t "$pkgdir/usr/share/licenses/$pkgname" LICENSE NOTICE

	# Программы.
	install -Dm755 "$srcdir/bin/clock" "$pkgdir/usr/bin/mos-clock"
	install -Dm755 "$srcdir/bin/clockd" "$pkgdir/usr/bin/mos-clockd"
	install -Dm755 "$srcdir/bin/mnt" "$pkgdir/usr/bin/mnt"
	install -Dm755 "$srcdir/bin/defapp" "$pkgdir/usr/bin/defapp" # приложение по умолчанию для типа файла
	install -Dm755 "$srcdir/bin/aliastool" "$pkgdir/usr/bin/aliastool" # алиасы шелла: блок-маркер в rc-файле
	install -Dm755 "$srcdir/bin/minicommander" "$pkgdir/usr/bin/minicommander" # строчный проводник ex
	install -Dm755 "$srcdir/bin/arkancrypt" "$pkgdir/usr/bin/arkancrypt" # зашифрованный архив: LUKS2 в файле через udisks2
	install -Dm755 "$srcdir/bin/lagezentrum" "$pkgdir/usr/bin/lagezentrum" # база знаний в архиве: окно открывает лаунчер (lagezentrum.desktop)
	ln -s lagezentrum "$pkgdir/usr/bin/lage" # короткая команда запуска
	install -Dm644 dist/bash/ex.bash "$pkgdir/usr/share/mos/ex.bash" # функция ex (строчный проводник)
	install -Dm644 dist/bash/shellrc "$pkgdir/usr/share/mos/shellrc" # оболочка MOS: подключает aliastool --ensure
	install -Dm755 "$srcdir/bin/wifi" "$pkgdir/usr/bin/wifi"
	ln -s wifi "$pkgdir/usr/bin/bluetooth" # то же окно с вкладкой bluetooth
	install -Dm755 "$srcdir/bin/layouttool" "$pkgdir/usr/bin/layouttool"
	install -Dm755 "$srcdir/bin/monitortool" "$pkgdir/usr/bin/monitortool" # мониторы и рабочие столы: служба mos-monitors — ниже, со всеми
	install -Dm755 "$srcdir/bin/intrusive" "$pkgdir/usr/bin/intrusive"
	install -Dm755 "$srcdir/bin/map" "$pkgdir/usr/bin/map" # карта: данные и холсты — в XDG-папках пользователя
	install -Dm755 "$srcdir/bin/volume" "$pkgdir/usr/bin/volume" # звук: окно — служба mos-volume, win+shift+v
	install -Dm755 "$srcdir/bin/superfetch" "$pkgdir/usr/bin/superfetch" # системная сводка: окно открывает лаунчер (mos-superfetch.desktop)
	# Имя системы: пакет владеет /etc/os-release (на Arch этот путь ничей — pacman заменит им ссылку на Arch).
	# Копия в /usr/share/mos — источник для mos.install, который перезаписывает /usr/lib/os-release
	# (этот путь принадлежит пакету filesystem, файл туда положить нельзя — pacman бы запретил установку).
	install -Dm644 dist/os-release/os-release "$pkgdir/etc/os-release"
	install -Dm644 dist/os-release/os-release "$pkgdir/usr/share/mos/os-release"
	# Помощник superfetch: читает планки памяти (SMBIOS), запускается только
	# через pkexec по правилу org.mos.superfetch.memory.
	install -Dm755 "$srcdir/bin/superfetch-helper" "$pkgdir/usr/lib/mos/superfetch-helper"
	install -Dm644 dist/polkit-1/actions/org.mos.superfetch.policy \
		"$pkgdir/usr/share/polkit-1/actions/org.mos.superfetch.policy"

	# screenspy: скриншоты, запись и мгновенный повтор. Повтор и запись — службы пользователя mos-replay@ и
	# mos-record@ (ниже, со всеми), клавиши — в правилах sway. Скрипт после сохранения вызывает gpu-screen-recorder.
	# Автоочистка (старые файлы screenspy — в корзину) включена пакетом: ссылка в timers.target.wants, как у geoip;
	# дни и выключение — в окне screenspy.
	install -Dm755 "$srcdir/bin/screenspy" "$pkgdir/usr/bin/screenspy"
	install -Dm755 dist/screenspy/screenspy-saved "$pkgdir/usr/lib/mos/screenspy-saved"
	install -d "$pkgdir/usr/lib/systemd/user/timers.target.wants"
	ln -s ../mos-screenspy-clean.timer \
		"$pkgdir/usr/lib/systemd/user/timers.target.wants/mos-screenspy-clean.timer"

	# disktool: место на дисках. Слежение (раз в час, уведомление, когда места мало) и автоочистка (раз в день) включены
	# пакетом, как автоочистка screenspy; что чистить само, выбирают в окне, по умолчанию — ничего. Систему чистит
	# помощник: из окна — через pkexec по правилам org.mos.disktool, сам — системная служба mos-disktool-clean.
	install -Dm755 "$srcdir/bin/disktool" "$pkgdir/usr/bin/disktool"
	install -Dm755 "$srcdir/bin/disktool-helper" "$pkgdir/usr/lib/mos/disktool-helper"
	install -Dm644 dist/polkit-1/actions/org.mos.disktool.policy \
		"$pkgdir/usr/share/polkit-1/actions/org.mos.disktool.policy"
	ln -s ../mos-disktool-watch.timer \
		"$pkgdir/usr/lib/systemd/user/timers.target.wants/mos-disktool-watch.timer"
	ln -s ../mos-disktool-clean.timer \
		"$pkgdir/usr/lib/systemd/user/timers.target.wants/mos-disktool-clean.timer"
	install -Dm644 -t "$pkgdir/usr/lib/systemd/system" \
		dist/systemd/system/mos-disktool-clean.service dist/systemd/system/mos-disktool-clean.timer
	install -d "$pkgdir/usr/lib/systemd/system/timers.target.wants"
	ln -s ../mos-disktool-clean.timer \
		"$pkgdir/usr/lib/systemd/system/timers.target.wants/mos-disktool-clean.timer"

	# clock: служба clockd включена пакетом — иначе после перезагрузки будильники молчали бы, пока не откроют часы.
	install -d "$pkgdir/usr/lib/systemd/user/default.target.wants"
	ln -s ../mos-clockd.service \
		"$pkgdir/usr/lib/systemd/user/default.target.wants/mos-clockd.service"

	# Экран входа на tty1: greetd (свои настройки — через дополнение службы), в нём cage и kitty с greeter. После входа —
	# sway (с --unsupported-gpu, если загружен драйвер NVIDIA). Службу greetd включает mos.install.
	install -Dm755 "$srcdir/bin/greeter" "$pkgdir/usr/lib/mos/greeter"
	install -Dm755 dist/greeter/greeter-session "$pkgdir/usr/lib/mos/greeter-session"
	install -Dm755 dist/greeter/sway-session "$pkgdir/usr/lib/mos/sway-session"
	install -Dm644 dist/greeter/greetd.toml "$pkgdir/usr/share/mos/greetd.toml"
	install -Dm644 dist/greeter/kitty.conf "$pkgdir/usr/share/mos/greeter/kitty.conf"
	install -Dm644 dist/systemd/system/greetd.service.d/mos.conf \
		"$pkgdir/usr/lib/systemd/system/greetd.service.d/mos.conf"

	# gatekeeper: агент polkit на всю сессию, без прав root. Запускает его графический слой, окно — тоже там.
	install -Dm755 "$srcdir/bin/gatekeeper" "$pkgdir/usr/lib/mos/gatekeeper"

	# Графический слой: конфиг quickshell (служба mos-shell и правило sway — ниже, со всеми).
	install -Dm644 -t "$pkgdir/etc/xdg/quickshell/mos" dist/quickshell/mos/*.qml dist/quickshell/mos/herald.wav
	install -Dm644 dist/pam.d/mos-guard "$pkgdir/etc/pam.d/mos-guard" # пароль для neugier-guard

	# kitty: сочетания, которые kitty перестаёт перехватывать и отдаёт утилитам (ctrl+shift+z — Lagezentrum).
	install -Dm644 dist/kitty/kitty.conf "$pkgdir/etc/xdg/kitty/kitty.conf"
	# Компактный терминал: настройки kitten quick-access-terminal по умолчанию (клавиши win+shift+enter и win+enter — в правилах sway ниже).
	install -Dm644 dist/kitty/quick-access-terminal.conf "$pkgdir/etc/xdg/kitty/quick-access-terminal.conf"

	# Лаунчер (win+d): окно рисует графический слой, правило sway — ниже, со всеми.
	install -Dm755 "$srcdir/bin/launch" "$pkgdir/usr/bin/launch"
	# История буфера обмена (win+v): окно рисует графический слой, служба mos-clipboard (запись, cliphist) и правило sway — ниже, со всеми.
	install -Dm755 "$srcdir/bin/clip" "$pkgdir/usr/bin/clip"
	# Пароли из lagezentrum (win+p, win+ctrl+v): окно и круг рисует графический слой, служба mos-passbase и правило sway — ниже, со всеми.
	install -Dm755 "$srcdir/bin/passbase" "$pkgdir/usr/bin/passbase"
	# Полноэкранные утилиты MOS (map, clock, powermenu, wifi, volume, superfetch, lagezentrum) — обычные .desktop-файлы: их видят лаунчер и другие меню.
	install -Dm644 -t "$pkgdir/usr/share/applications" dist/applications/*.desktop

	# Помощник wifi: читает пароль из /var/lib/iwd, запускается только
	# через pkexec по правилу org.mos.wifi.show-password.
	install -Dm755 "$srcdir/bin/wifi-pass" "$pkgdir/usr/lib/mos/wifi-pass"
	install -Dm644 dist/polkit-1/actions/org.mos.wifi.policy \
		"$pkgdir/usr/share/polkit-1/actions/org.mos.wifi.policy"

	# VPN во вкладке wifi: помощник для /etc/wireguard (через pkexec),
	# килл-свич для wg-quick, правила polkit: список — без пароля,
	# добавить и удалить — с паролем, включить и выключить wg-quick@ —
	# без пароля для wheel.
	install -Dm755 "$srcdir/bin/vpn-conf" "$pkgdir/usr/lib/mos/vpn-conf"
	install -Dm755 dist/vpn/vpn-killswitch "$pkgdir/usr/lib/mos/vpn-killswitch"
	install -Dm644 dist/polkit-1/actions/org.mos.vpn.policy \
		"$pkgdir/usr/share/polkit-1/actions/org.mos.vpn.policy"
	install -Dm644 dist/polkit-1/rules.d/50-mos-vpn.rules \
		"$pkgdir/usr/share/polkit-1/rules.d/50-mos-vpn.rules"

	# Bluetooth и звук: подключились наушники — звук в них, микрофон остаётся компьютера. Службу bluetooth включает mos.install.
	install -Dm644 -t "$pkgdir/usr/share/wireplumber/wireplumber.conf.d" dist/wireplumber/wireplumber.conf.d/*.conf
	install -Dm644 -t "$pkgdir/usr/share/wireplumber/scripts/mos" dist/wireplumber/scripts/mos/*.lua

	# Wi-Fi ведёт iwd, NetworkManager — всё остальное.
	install -Dm644 dist/iwd/main.conf "$pkgdir/etc/iwd/main.conf"
	install -Dm644 dist/NetworkManager/conf.d/50-mos-wifi.conf \
		"$pkgdir/usr/lib/NetworkManager/conf.d/50-mos-wifi.conf"

	# clock и окна powermenu, wifi, volume и superfetch, повтор и запись screenspy: службы пользователя, D-Bus, клавиши и правила sway.
	install -Dm644 -t "$pkgdir/usr/lib/systemd/user" dist/systemd/user/*.service dist/systemd/user/*.target dist/systemd/user/*.timer
	install -Dm644 -t "$pkgdir/usr/share/dbus-1/services" dist/dbus-1/services/*.service
	install -Dm644 -t "$pkgdir/etc/sway/config.d" dist/sway/config.d/*.conf

	# powermenu: сама утилита, помощник автосна (через pkexec) и службы-сторожа, правила
	# polkit: автосон и отмена отложенного действия — без пароля для wheel.
	install -Dm755 "$srcdir/bin/powermenu" "$pkgdir/usr/bin/powermenu"
	install -Dm755 "$srcdir/bin/power-conf" "$pkgdir/usr/lib/mos/power-conf"
	install -Dm644 dist/polkit-1/actions/org.mos.power.policy \
		"$pkgdir/usr/share/polkit-1/actions/org.mos.power.policy"
	install -Dm644 dist/polkit-1/rules.d/50-mos-power.rules \
		"$pkgdir/usr/share/polkit-1/rules.d/50-mos-power.rules"
	install -Dm644 -t "$pkgdir/usr/lib/systemd/system" \
		dist/systemd/system/mos-autosleep.service dist/systemd/system/mos-autosleep-once.service

	# arkancrypt: перед сном и выключением logind ждёт, пока архив закроется, до 15 секунд, а не 5.
	install -Dm644 dist/systemd/logind.conf.d/50-mos.conf \
		"$pkgdir/usr/lib/systemd/logind.conf.d/50-mos.conf"

	# mnt: вставили съёмный диск — уведомление (служба пользователя mos-disk-appeared@).
	install -Dm644 dist/udev/99-mos-disk.rules "$pkgdir/usr/lib/udev/rules.d/99-mos-disk.rules"

	# База стран для карты vpn в wifi: обновлялка от своего пользователя
	# пишет /var/lib/mos-geoip. Таймер включён пакетом (ссылка в
	# timers.target.wants, как у man-db), а запускает его при установке хук
	# pacman — после того как хуки systemd создали пользователя и перечитали
	# службы.
	install -Dm755 "$srcdir/bin/geoip-update" "$pkgdir/usr/lib/mos/geoip-update"
	install -Dm644 dist/geoip/mos-geoip.sysusers "$pkgdir/usr/lib/sysusers.d/mos-geoip.conf"
	install -Dm644 -t "$pkgdir/usr/lib/systemd/system" \
		dist/geoip/mos-geoip-update.service dist/geoip/mos-geoip-update.timer
	install -d "$pkgdir/usr/lib/systemd/system/timers.target.wants"
	ln -s ../mos-geoip-update.timer \
		"$pkgdir/usr/lib/systemd/system/timers.target.wants/mos-geoip-update.timer"
	install -Dm644 dist/geoip/90-mos-geoip.hook "$pkgdir/usr/share/libalpm/hooks/90-mos-geoip.hook"
}
