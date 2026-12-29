// disktool-helper — помощник утилиты disktool: то, для чего нужны права
// root. Запускается через pkexec по правилу
// dist/polkit-1/actions/org.mos.disktool.policy:
//
//	disktool-helper auto logs|packages|orphans ЧИСЛО — настройка автоочистки
//	                    блока / в /etc/mos/disktool.json (org.mos.disktool.auto)
//
// Помощник ничему не верит: имя настройки — из готового списка, значение —
// из тех, что можно выбрать в окне (disktool.Auto), путей и имён пакетов он
// не принимает.
package main

import (
	"errors"
	"fmt"
	"os"
	"slices"
	"strconv"

	"mos/internal/disktool"
)

func main() {
	if err := run(disktool.RootConf, os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

var errUsage = errors.New("usage: disktool-helper auto logs|packages|orphans <number>")

func run(conf string, args []string) error {
	if len(args) != 3 || args[0] != "auto" {
		return errUsage
	}
	kind := disktool.AutoKind(args[1])
	v, err := strconv.Atoi(args[2])
	if err != nil || !slices.Contains([]disktool.AutoKind{disktool.AutoLogs, disktool.AutoPackages, disktool.AutoOrphans}, kind) ||
		kind == disktool.AutoOrphans && v != 0 && v != 1 {
		return errUsage
	}
	_, err = disktool.SaveAuto(conf, func(a *disktool.Auto) { kind.Set(a, v) })
	return err
}
