package main

// sway.go — вопросы к sway прямо в его сокет (i3-ipc), с пределом времени:
// раскладка нужна каждую секунду, и запускать ради неё swaymsg накладно.

import (
	"encoding/binary"
	"errors"
	"io"
	"net"
	"time"
)

// Типы сообщений i3-ipc.
const (
	ipcCommand = 0
	ipcOutputs = 3
	ipcTree    = 4
	ipcInputs  = 100
)

// swayAsk — одно сообщение sway и его ответ (JSON).
func swayAsk(sock string, typ uint32, payload string) ([]byte, error) {
	if sock == "" {
		return nil, errors.New("sway is not running")
	}
	c, err := net.DialTimeout("unix", sock, cmdLimit)
	if err != nil {
		return nil, err
	}
	defer c.Close()
	c.SetDeadline(time.Now().Add(cmdLimit))
	msg := []byte("i3-ipc")
	msg = binary.NativeEndian.AppendUint32(msg, uint32(len(payload)))
	msg = binary.NativeEndian.AppendUint32(msg, typ)
	if _, err := c.Write(append(msg, payload...)); err != nil {
		return nil, err
	}
	head := make([]byte, 14)
	if _, err := io.ReadFull(c, head); err != nil {
		return nil, err
	}
	n := binary.NativeEndian.Uint32(head[6:])
	if string(head[:6]) != "i3-ipc" || n > 16<<20 {
		return nil, errors.New("sway ipc: bad reply")
	}
	data := make([]byte, n)
	_, err = io.ReadFull(c, data)
	return data, err
}
