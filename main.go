package main

import (
	"context"
	"fmt"
	"log"
	"time"

	"github.com/gastrader/firecracker-sandbox/internal/config"
	"github.com/gastrader/firecracker-sandbox/internal/fc"
	"github.com/gastrader/firecracker-sandbox/internal/layers"
	ivsock "github.com/gastrader/firecracker-sandbox/internal/vsock"
)

func main() {
	cfg, err := config.Load(".env")
	if err != nil {
		log.Fatalf("config: %v", err)
	}

	// Set up the content-addressed layer cache and compose a dm-snapshot COW device for this VM.
	composer, err := layers.NewComposer(
		cfg.RootfsPath,
		cfg.LayerCacheDir,
		cfg.LayerCacheMaxMB*1024*1024,
		cfg.LayerCOWMaxMB,
	)
	if err != nil {
		log.Fatalf("layer composer: %v", err)
	}

	vmID := fmt.Sprintf("%d", time.Now().UnixNano())

	// Code files to inject into the VM rootfs via the content-addressed cache.
	codeFiles := []layers.FileEntry{
		{Path: "/app/hello.py", Content: []byte(`print("hello from code layer!")`), Mode: 0o644},
	}

	rootfsDevice, cleanupLayers, err := composer.Compose(vmID, codeFiles)
	if err != nil {
		log.Fatalf("compose layers: %v", err)
	}
	defer cleanupLayers() 

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	m := fc.NewMachine(fc.Config{
		SocketPath: cfg.SocketPath,
		KernelPath: cfg.KernelPath,
		RootfsPath: rootfsDevice, // /dev/mapper/vm-<id> — COW view of base
		VsockUDS:   cfg.VsockUDS,
		GuestCID:   cfg.GuestCID,
		Ephemeral:  false, // layer system owns the COW lifecycle
		Net: &fc.NetworkConfig{
			TAPName:      cfg.TAPName,
			HostIP:       cfg.HostIP,
			GuestIP:      cfg.GuestIP,
			GuestMAC:     cfg.GuestMAC,
			HostIface:    cfg.HostIface,
			AllowedPorts: cfg.AllowedPorts,
		},
	})

	log.Println("starting VM...")
	if err := m.Start(ctx); err != nil {
		log.Fatalf("start: %v", err)
	}
	defer m.Stop()

	log.Println("waiting for agent...")
	conn, err := ivsock.Dial(ctx, cfg.VsockUDS, cfg.AgentPort)
	if err != nil {
		log.Fatalf("dial agent: %v", err)
	}

	guest := ivsock.NewGuest(conn)
	defer guest.Close()

	for _, cmd := range [][]string{
		{"uname", "-a"},
		{"ip", "addr", "show", "eth0"},
		{"ip", "route"},
		{"bash", "-c", "timeout 5 bash -c 'exec 3<>/dev/tcp/8.8.8.8/443'  2>/dev/null && echo 'port 443 (HTTPS): OPEN' || echo 'port 443 (HTTPS): BLOCKED'"},
		{"bash", "-c", "timeout 5 bash -c 'exec 3<>/dev/tcp/1.1.1.1/80'  2>/dev/null && echo 'port 80  (HTTP):  OPEN' || echo 'port 80  (HTTP):  BLOCKED'"},
	} {
		result, err := guest.Exec(cmd)
		if err != nil {
			log.Fatalf("exec %v: %v", cmd, err)
		}
		fmt.Printf("$ %s\n%s", cmd[0], result.Stdout)
		if result.Stderr != "" {
			fmt.Printf("stderr: %s", result.Stderr)
		}
	}
}
