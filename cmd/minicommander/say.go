package main

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

// say — ошибка словами для окна: сначала причина, потом имя файла
// («permission denied: secret»), без полного пути и названия вызова. Не
// влезает — обрежется имя, а причина останется видна.
func say(err error) string {
	var link *os.LinkError
	var path *fs.PathError
	text := err.Error()
	switch {
	case errors.As(err, &link):
		name := link.Old
		if errors.Is(link.Err, fs.ErrExist) {
			name = link.New // занято новое место
		}
		return strings.Replace(text, link.Error(), reason(link.Err)+": "+filepath.Base(name), 1)
	case errors.As(err, &path):
		return strings.Replace(text, path.Error(), reason(path.Err)+": "+filepath.Base(path.Path), 1)
	}
	return text
}

// reason — причина ошибки без пути и названия вызова: «permission denied».
func reason(err error) string {
	var no syscall.Errno
	if errors.As(err, &no) {
		return no.Error()
	}
	return err.Error()
}
