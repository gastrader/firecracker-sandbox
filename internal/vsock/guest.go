package vsock

import (
	"encoding/json"
	"fmt"
	"net"

	"github.com/gastrader/firecracker-sandbox/internal/proto"
)

type GuestConn interface {
	Exec(command []string) (*proto.ExecResult, error)
	Close() error
}

type Guest struct {
	conn net.Conn
	enc  *json.Encoder
	dec  *json.Decoder
}

func NewGuest(conn net.Conn) *Guest {
	return &Guest{conn: conn, enc: json.NewEncoder(conn), dec: json.NewDecoder(conn)}
}

func (g *Guest) Exec(command []string) (*proto.ExecResult, error) {
	if err := g.enc.Encode(proto.ExecRequest{Command: command}); err != nil {
		return nil, fmt.Errorf("send: %w", err)
	}
	var result proto.ExecResult
	if err := g.dec.Decode(&result); err != nil {
		return nil, fmt.Errorf("recv: %w", err)
	}
	return &result, nil
}

func (g *Guest) Close() error { return g.conn.Close() }
