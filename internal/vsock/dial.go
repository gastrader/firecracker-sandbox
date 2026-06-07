package vsock

import (
	"bufio"
	"context"
	"fmt"
	"net"
	"strings"
	"time"
)

// Dial retries until the guest agent answers or ctx is cancelled.
func Dial(ctx context.Context, udsPath string, port uint32) (net.Conn, error) {
	ticker := time.NewTicker(200 * time.Millisecond)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-ticker.C:
			conn, err := tryDial(udsPath, port)
			if err == nil {
				return conn, nil
			}
		}
	}
}

func tryDial(udsPath string, port uint32) (net.Conn, error) {
	conn, err := net.DialTimeout("unix", udsPath, time.Second)
	if err != nil {
		return nil, err
	}

	// Firecracker vsock handshake:
	// host writes  "CONNECT <port>\n"
	// Firecracker  replies "OK <assigned-host-port>\n"
	conn.SetDeadline(time.Now().Add(time.Second))
	if _, err := fmt.Fprintf(conn, "CONNECT %d\n", port); err != nil {
		conn.Close()
		return nil, fmt.Errorf("CONNECT write: %w", err)
	}

	line, err := bufio.NewReader(conn).ReadString('\n')
	if err != nil {
		conn.Close()
		return nil, fmt.Errorf("ACK read: %w", err)
	}
	if !strings.HasPrefix(line, "OK ") {
		conn.Close()
		return nil, fmt.Errorf("unexpected ACK: %q", line)
	}

	conn.SetDeadline(time.Time{})
	return conn, nil
}
