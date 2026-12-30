<p align="center">
  <picture>
    <source media="(prefers-color-scheme: light)" srcset="assets/mos-logo-light.svg">
    <img src="assets/mos-logo.svg" alt="MOS" width="240">
  </picture>
</p>

<p align="center">
  <b>Arch Linux where the whole system looks and works the same way.</b>
</p>

<p align="center">
  <b>English</b> · <a href="README.ru.md">Русский</a>
</p>

<p align="center">
  <a href="#utilities">Utilities</a> ·
  <a href="#installation">Installation</a> ·
  <a href="#first-steps">First steps</a> ·
  <a href="#security">Security</a> ·
  <a href="#license">License</a>
</p>

<p align="center">
  <img src="assets/desktop.png" alt="The MOS desktop: superfetch, clock, volume and powermenu" width="100%">
</p>

## What it is

**All the power of Arch Linux in a convenient and pleasant form.**

Arch gives you the most possibilities, but it is complex and inconvenient. Every system function is a separate component. They are written by different people, and each has its own interface, often an outdated one. Even more often there is no interface at all, just a set of flags you have to look up every time. That is the price of power and openness.

Between these components and the user, MOS adds a layer with one functional and visual style that meets modern standards. The capabilities of the standard tools are not only kept but in places extended. No standard component is removed or fully replaced: you can still use all of them without restrictions.

MOS also has applications that stand entirely on their own, such as a map and a knowledge base.

> **The code is written by AI.** The idea is entirely mine: I think through the features and write the specifications myself, and AI writes the code from them. If you have doubts about such code (which is quite justified), you can check all of it: it is fully open. If you find a bug or know what could be better, open an issue. And please keep in mind: without AI, this free product would not exist at all.

<p align="center">
  <img src="assets/arkancrypt.gif" alt="arkancrypt: an archive is opened with a password" width="800">
</p>

<p align="center">
  <img src="assets/wifi.gif" alt="wifi: turning on a VPN, the map shows the server's country" width="800">
</p>

<p align="center">
  <img src="assets/lagezentrum.gif" alt="Lagezentrum: a note, a database, a board, a journal and the graph" width="100%">
</p>

<p align="center">
  <img src="assets/map.gif" alt="map: an OpenStreetMap map and a satellite image" width="100%">
</p>

## Utilities

| Name | Type | What it does | Status | How to open |
| --- | --- | --- | --- | --- |
| **arkancrypt** | Standalone | Encrypted archive for your data | Ready | `Win+Shift+A` |
| **screenspy** | Standalone | Screenshots, screen recording and instant replay | Ready | Command `screenspy` |
| **intrusive** | Standalone | Reminds you to rest and sleep, protects from prying eyes | Ready | Command `intrusive` |
| **map** | Standalone | Map with OSM data and satellite images | Half done | From launch |
| **minicommander** | Standalone | Compact file manager right in the terminal lines | Half done | Command `ex` |
| **launch** | System control | Application menu with search | Ready | `Win+D` |
| **clock** | System control | Clock, alarms, timers, stopwatch and calendar | Ready | `Win+W` |
| **powermenu** | System control | Sleep, log out, restart, shut down and update, now or with a delay | Ready | `Win+O` |
| **volume** | System control | Sound: output, input and the volume of individual programs | Ready | `Win+Shift+V` |
| **wifi** | System control | Wi-Fi networks, VPN over WireGuard, Bluetooth devices | Ready | From launch |
| **mnt** | System control | Disks and flash drives: mounting and ejecting | Ready | Command `mnt` |
| **disktool** | System control | Disk space: what takes it up, cleaning and low-space warnings | Ready | Command `disktool` |
| **clip** | System control | Clipboard history | Ready | `Win+V` |
| **passbase** | System control | Passwords from lagezentrum: pick a row, paste its columns one by one | Ready | `Win+P`, `Win+Ctrl+V` |
| **herald** | System control | Notifications: history, permissions for programs and a quiet mode | Ready | `Win+N` |
| **gatekeeper** | System control | Password window for programs that need administrator rights | Ready | Appears by itself |
| **layouttool** | System control | Keyboard layouts | Ready | Command `layouttool` |
| **monitortool** | System control | Monitors, their arrangement and workspaces | Ready | Command `monitortool` |
| **defapp** | System control | Which application opens which type of file | Ready | Command `defapp` |
| **aliastool** | System control | Short names for terminal commands (aliases) | Ready | Command `aliastool` |
| **superfetch** | System control | System and hardware summary with a miniature of your build | Ready | From launch |
| **greeter** | System control | Login screen | Ready | Appears by itself at startup |
| **Lagezentrum** | Standalone | Knowledge base | In progress | From launch |
| **supercommander** | Standalone | Large file manager | Planned | — |
| **skyline** | System control | On-screen bar: workspaces, time and system state | Planned | — |
| **astropath** | System control | Finding, installing and removing programs from pacman and the AUR | Planned | — |
| **Eco** | System control | Power limit for the processor and graphics card | Planned | — |
| **archangel** | System control | Managing and creating services | Planned | — |

<p align="center">
  <img src="assets/mnt.gif" alt="mnt: mounting and ejecting a flash drive" width="700">
</p>

<p align="center">
  <img src="assets/layouttool.gif" alt="layouttool: searching for a layout" width="700">
</p>

<p align="center">
  <img src="assets/screenspy.gif" alt="screenspy: settings for screenshots, recording and replay" width="700">
</p>

## Installation

> MOS is under active development, and the installer has been tested on a limited number of machines. Try it in a virtual machine first, and back up important data before installing to a disk.

You need a computer with an x86_64 processor and an internet connection. There are three ways:

| Method | Who it is for |
| --- | --- |
| [ISO image](#iso-image) | You are installing a system from scratch |
| [With pacman](#with-pacman) | Arch Linux is already installed |
| [Manual build](#manual-build) | You want to build MOS from source yourself |

### ISO image

> The image has not been published yet; the link will appear here. For now, you can install MOS [with pacman](#with-pacman) or [build it manually](#manual-build).

1. Download the image.
2. Write it to a flash drive with one of these programs. **The data on the flash drive will be erased.**
   - [Rufus](https://rufus.ie) for Windows. If it asks for a write mode, choose DD.
   - [balenaEtcher](https://etcher.balena.io) for Windows, macOS and Linux.
   - [Ventoy](https://www.ventoy.net) for Windows and Linux. You prepare the flash drive once, then simply copy images to it.
3. Turn off Secure Boot in the BIOS/UEFI settings and boot from the flash drive. The MOS installer opens by itself.
4. Connect to a network, fill in the items and choose `install mos`. **Before that, check which disk and which partitions are selected.**
5. When the installation is finished, remove the flash drive and press `Enter`: the computer will restart.

### With pacman

1. Download the key that signs the MOS packages and look at its fingerprint:

   ```sh
   curl -fLO https://github.com/Reichskampfmagier/MOS/releases/download/repo/mos.asc
   gpg --show-keys --with-fingerprint mos.asc
   ```

   It must be: `1D3D 0795 4B34 E89D 435E  4832 BB80 C7DC 4A6C A6BF`.

2. If the fingerprint matches, add the key to the trusted ones:

   ```sh
   sudo pacman-key --add mos.asc
   sudo pacman-key --lsign-key 1D3D07954B34E89D435E4832BB80C7DC4A6CA6BF
   ```

3. Add the repository to the end of `/etc/pacman.conf`:

   ```ini
   [mos]
   SigLevel = Required
   Server = https://github.com/Reichskampfmagier/MOS/releases/download/repo
   ```

4. Update the system and install MOS:

   ```sh
   sudo pacman -Syu mos
   ```

5. Complete the [setup after installation](#after-installing-with-methods-2-and-3).

From then on, MOS updates together with the system: `sudo pacman -Syu`.

### Manual build

This builds the same package, but on your own computer. Two dependencies, `mos-keyring` and `yay`, are not in the Arch repositories, so they are built first.

```sh
sudo pacman -Syu --needed git base-devel
git clone https://github.com/Reichskampfmagier/MOS.git
cd MOS
(cd keyring && makepkg -si)
(cd yay && makepkg -si)
makepkg -si
```

If you already have `yay`, skip its line. Then complete the [setup after installation](#after-installing-with-methods-2-and-3).

To update MOS, run `git pull` and `makepkg -si` in the same folder.

### After installing with methods 2 and 3

This section is for installation with pacman and for the manual build.

1. **Wi-Fi.** MOS controls it through iwd. The connection will drop, and you will have to enter your network passwords again in `wifi`:

   ```sh
   sudo systemctl enable --now iwd
   sudo systemctl mask --now wpa_supplicant
   ```

   If you have NetworkManager, restart it: `sudo systemctl restart NetworkManager`.

2. **VPN**, if you need it:

   ```sh
   sudo systemctl enable --now systemd-resolved
   sudo ln -sf ../run/systemd/resolve/stub-resolv.conf /etc/resolv.conf
   ```

3. **Sway.** If you have your own sway config, add this line to it; without it, the MOS shortcuts will not work:

   ```
   include /etc/sway/config.d/*
   ```

4. **Restart.** The MOS login screen will greet you. If you already have another login screen, MOS will not replace it.

## First steps

Press `Win+D`, find a utility by name and press `Enter`. Or type its command in a terminal. In almost every utility, `h` opens help.

### System shortcuts

| Shortcut | Action |
| --- | --- |
| `Win+D` | Application menu |
| `Win+Enter` | Terminal |
| `Win+Shift+A` | arkancrypt window |

## Security

**There has been no independent security audit.** Testing is limited too: MOS has been checked on a limited number of machines.

- The utilities run without sudo. A password is needed only for actions that require it.
- arkancrypt uses existing LUKS2 encryption and has no cryptography of its own.
- arkancrypt protects files while the archive is closed. An open archive is accessible to programs running as your user.
- A forgotten archive password cannot be recovered unless you created a recovery key in advance.
- Keep a copy of important data separately from MOS.

### Found a bug?

The code is fully open, so nothing stops you from auditing its security, finding and pointing out mistakes, and helping me bring the code up to your higher standards by showing what could be better.

- **A bug or bad code**: open an issue saying what is wrong, where, and how to reproduce it.
- **A vulnerability**: report it privately through the Security → Report a vulnerability tab, so that it is not exploited before it is fixed.

## License

MOS is distributed under the [GNU GPL version 3](LICENSE) with [additional terms](NOTICE).

The code may be used, modified and distributed, including for money. If you distribute MOS or a modified version:

- give the recipients the source code under the same license;
- keep the attribution to the author;
- state that the version has been modified, and do not present it as the original.

The license does not grant rights to the names and logos of MOS, Lagezentrum and arkancrypt.
