package main

import "mos/internal/menuwin"

// Окно лаунчера — общее окно-меню MOS (internal/menuwin): обычное
// плавающее kitty-окно (правило sway в 50-mos-terminal.conf), его
// держит скрытым в scratchpad служба mos-launch, win+d показывает и
// прячет его через sway.
var menu = menuwin.Window{Unit: "mos-launch.service", AppID: "mos-launch"}
