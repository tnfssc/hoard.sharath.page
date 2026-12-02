package relay

import (
	"net"
	"sync"
	"time"
)

// splice copies bytes both ways between a and b until both directions end.
// Each direction is bounded by idle: a read or write that makes no progress
// for that long fails. When one side finishes sending, the other side gets
// a half-close, so responses still flow.
func splice(a, b net.Conn, idle time.Duration) {
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		copyIdle(b, a, idle)
		closeWrite(b)
	}()
	go func() {
		defer wg.Done()
		copyIdle(a, b, idle)
		closeWrite(a)
	}()
	wg.Wait()
	a.Close()
	b.Close()
}

// copyIdle is io.Copy with per-operation deadlines, so a stalled peer can't
// hold the splice open forever.
func copyIdle(dst, src net.Conn, idle time.Duration) {
	buf := make([]byte, 32<<10)
	for {
		_ = src.SetReadDeadline(time.Now().Add(idle))
		n, err := src.Read(buf)
		if n > 0 {
			_ = dst.SetWriteDeadline(time.Now().Add(idle))
			if _, werr := dst.Write(buf[:n]); werr != nil {
				return
			}
		}
		if err != nil {
			return
		}
	}
}

// closeWrite half-closes c. TCP supports it directly; a yamux stream's Close
// sends FIN and keeps the read side open.
func closeWrite(c net.Conn) {
	if cw, ok := c.(interface{ CloseWrite() error }); ok {
		_ = cw.CloseWrite()
		return
	}
	_ = c.Close()
}
