package config

import (
	"bufio"
	"fmt"
	"os"
	"strconv"
	"strings"
)

type Config struct {
	SocketPath string
	VsockUDS   string
	GuestCID   uint32
	KernelPath string
	RootfsPath string
	AgentPort  uint32
	TAPName    string
	HostIP     string
	GuestIP    string
	GuestMAC   string
	HostIface  string
	AllowedPorts []uint16

	// Layer cache settings (used by internal/layers).
	LayerCacheDir   string // default /var/cache/sandbox
	LayerCacheMaxMB int64  // max total MiB for cached code-layer images
	LayerCOWMaxMB   int64  // per-VM COW sparse file size in MiB
}

func Load(path string) (*Config, error) {
	if err := loadFile(path); err != nil && !os.IsNotExist(err) {
		return nil, fmt.Errorf("load %s: %w", path, err)
	}

	cfg := &Config{
		SocketPath:   getenv("FC_SOCKET_PATH", "/tmp/fc.socket"),
		VsockUDS:     getenv("FC_VSOCK_UDS", "/tmp/fc-vsock.sock"),
		GuestCID:     uint32(getenvInt("FC_GUEST_CID", 3)),
		KernelPath:   getenv("FC_KERNEL_PATH", ""),
		RootfsPath:   getenv("FC_ROOTFS_PATH", ""),
		AgentPort:    uint32(getenvInt("AGENT_PORT", 52525)),
		TAPName:      getenv("TAP_NAME", "tap0"),
		HostIP:       getenv("HOST_IP", "172.20.0.1"),
		GuestIP:      getenv("GUEST_IP", "172.20.0.2"),
		GuestMAC:     getenv("GUEST_MAC", "AA:FC:00:00:00:01"),
		HostIface:    getenv("HOST_IFACE", "eth0"),
		AllowedPorts: parsePortList(getenv("ALLOWED_PORTS", "53,443")),

		LayerCacheDir:   getenv("LAYER_CACHE_DIR", "/var/cache/sandbox"),
		LayerCacheMaxMB: int64(getenvInt("LAYER_CACHE_MAX_MB", 4096)),
		LayerCOWMaxMB:   int64(getenvInt("LAYER_COW_MAX_MB", 512)),
	}

	if cfg.KernelPath == "" {
		return nil, fmt.Errorf("FC_KERNEL_PATH is required")
	}
	if cfg.RootfsPath == "" {
		return nil, fmt.Errorf("FC_ROOTFS_PATH is required")
	}
	return cfg, nil
}

func loadFile(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()

	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		k = strings.TrimSpace(k)
		v = strings.TrimSpace(v)
		if os.Getenv(k) == "" {
			os.Setenv(k, v)
		}
	}
	return scanner.Err()
}

func getenv(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func getenvInt(key string, def int) int {
	if v := os.Getenv(key); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			return n
		}
	}
	return def
}

func parsePortList(s string) []uint16 {
	var ports []uint16
	for _, p := range strings.Split(s, ",") {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		n, err := strconv.Atoi(p)
		if err == nil && n > 0 && n <= 65535 {
			ports = append(ports, uint16(n))
		}
	}
	return ports
}
