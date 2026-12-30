// Package sdnotify — сообщения systemd от службы (sd_notify).
package sdnotify

import (
	"net"
	"os"
)

// Send — «READY=1» — служба работает, «STATUS=…» — что показать о ней.
// Запущены не службой — ничего.
func Send(msg string) {
	addr := os.Getenv("NOTIFY_SOCKET")
	if addr == "" {
		return
	}
	conn, err := net.DialUnix("unixgram", nil, &net.UnixAddr{Name: addr, Net: "unixgram"})
	if err != nil {
		return
	}
	defer conn.Close()
	_, _ = conn.Write([]byte(msg))
}
