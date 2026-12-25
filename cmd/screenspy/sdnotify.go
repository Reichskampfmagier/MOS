package main

import (
	"net"
	"os"
)

// sdNotify — сообщение systemd от службы (sd_notify): «READY=1» — запись
// идёт, «STATUS=…» — что показать о ней. Запущены не службой — ничего.
func sdNotify(msg string) {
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

func sdStatus(status string) { sdNotify("STATUS=" + status) }
