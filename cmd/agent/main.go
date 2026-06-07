package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"log"
	"net"
	"os/exec"

	"github.com/gastrader/firecracker-sandbox/internal/proto"
	"github.com/mdlayher/vsock"
)

const listenPort = 52525

func main() {
	l, err := vsock.Listen(listenPort, nil)
	if err != nil {
		log.Fatalf("vsock listen: %v", err)
	}
	defer l.Close()
	log.Printf("agent ready on vsock port %d", listenPort)

	for {
		conn, err := l.Accept()
		if err != nil {
			log.Printf("accept: %v", err)
			continue
		}
		go handle(conn)
	}
}

func handle(conn net.Conn) {
	defer conn.Close()
	scanner := bufio.NewScanner(conn)
	enc := json.NewEncoder(conn)

	for scanner.Scan() {
		var req proto.ExecRequest
		if err := json.Unmarshal(scanner.Bytes(), &req); err != nil || len(req.Command) == 0 {
			enc.Encode(proto.ExecResult{Stderr: "bad request", ExitCode: 1})
			continue
		}

		var stdout, stderr bytes.Buffer
		cmd := exec.Command(req.Command[0], req.Command[1:]...)
		cmd.Stdout = &stdout
		cmd.Stderr = &stderr

		exitCode := 0
		if err := cmd.Run(); err != nil {
			if ex, ok := err.(*exec.ExitError); ok {
				exitCode = ex.ExitCode()
			} else {
				exitCode = 1
			}
		}

		enc.Encode(proto.ExecResult{
			Stdout:   stdout.String(),
			Stderr:   stderr.String(),
			ExitCode: exitCode,
		})
	}
}
