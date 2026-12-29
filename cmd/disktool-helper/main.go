// disktool-helper — помощник утилиты disktool: то, для чего нужны права
// root. Первые две команды — через pkexec по правилам
// dist/polkit-1/actions/org.mos.disktool.policy, третья — служба
// mos-disktool-clean.service раз в день:
//
//	disktool-helper clean [packages] [logs] [crashes] [orphans=ПОДПИСЬ]
//	                    — очистить (org.mos.disktool.clean). Печатает по
//	                    строке на действие: «имя<TAB>байты<TAB>ошибка»
//	disktool-helper auto logs|packages|orphans ЧИСЛО — настройка автоочистки
//	                    в /etc/mos/disktool.json (org.mos.disktool.auto)
//	disktool-helper auto-run — автоочистка по этим настройкам
//
// Помощник ничему не верит: действия и настройки — из готового списка,
// путей и имён пакетов он не принимает, что удалить — считает сам. ПОДПИСЬ
// — от списка сирот, который видел человек (disktool.Digest): список с тех
// пор изменился — сироты остаются.
package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strconv"
	"strings"

	"mos/internal/disktool"
)

func main() {
	sys, err := disktool.Real()
	if err == nil {
		err = run(sys, os.Stdout, os.Args[1:])
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

var errUsage = errors.New(`usage:
  disktool-helper clean [packages] [logs] [crashes] [orphans=<digest>]
  disktool-helper auto logs|packages|orphans <number>
  disktool-helper auto-run`)

func run(sys disktool.Sys, out io.Writer, args []string) error {
	switch {
	case len(args) > 1 && args[0] == "clean":
		return clean(sys, out, args[1:])
	case len(args) == 3 && args[0] == "auto":
		return auto(sys.RootConf(), args[1], args[2])
	case len(args) == 1 && args[0] == "auto-run":
		a, err := disktool.LoadAuto(sys.RootConf())
		if err != nil {
			return err
		}
		n, err := sys.AutoRoot(a)
		fmt.Fprintln(out, "freed", disktool.Human(n))
		return err
	}
	return errUsage
}

func clean(sys disktool.Sys, out io.Writer, args []string) error {
	type job struct {
		name string
		do   func() (int64, error)
	}
	var jobs []job
	for _, a := range args { // сперва проверить всё, потом делать
		name, digest, _ := strings.Cut(a, "=")
		var do func() (int64, error)
		switch kind := disktool.Kind(name); {
		case kind == disktool.Orphans && digest != "":
			do = func() (int64, error) { return sys.CleanOrphans(digest) }
		case a == string(disktool.Packages):
			do = func() (int64, error) { return sys.CleanPackages(disktool.ManualKeep) }
		case a == string(disktool.Logs):
			do = func() (int64, error) { return sys.CleanLogs(disktool.ManualDays) }
		case a == string(disktool.Crashes):
			do = func() (int64, error) { return sys.CleanCrashes(0) }
		default:
			return errUsage
		}
		jobs = append(jobs, job{name, do})
	}
	for _, j := range jobs {
		n, err := j.do()
		text := ""
		if err != nil {
			text = strings.Join(strings.Fields(err.Error()), " ")
		}
		fmt.Fprintf(out, "%s\t%d\t%s\n", j.name, n, text)
	}
	return nil
}

func auto(conf, name, value string) error {
	kind := disktool.AutoKind(name)
	v, err := strconv.Atoi(value)
	if err != nil || !slices.Contains([]disktool.AutoKind{disktool.AutoLogs, disktool.AutoPackages, disktool.AutoOrphans}, kind) ||
		kind == disktool.AutoOrphans && v != 0 && v != 1 {
		return errUsage
	}
	_, err = disktool.SaveAuto(conf, func(a *disktool.Auto) { kind.Set(a, v) })
	return err
}
