package fc

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"time"
)

type Machine struct {
	cfg        Config
	client     *client
	proc       *exec.Cmd
	tempRootfs string
}

func NewMachine(cfg Config) *Machine {
	return &Machine{cfg: cfg, client: newClient(cfg.SocketPath)}
}

// Start returns once the API has accepted the boot request, not once the guest
// kernel is up — callers should retry their first vsock dial.
func (m *Machine) Start(ctx context.Context) error {
	if err := os.Remove(m.cfg.SocketPath); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("remove stale socket: %w", err)
	}

	rootfsPath := m.cfg.RootfsPath
	if m.cfg.Ephemeral {
		tmp := fmt.Sprintf("/tmp/rootfs-%d.ext4", time.Now().UnixNano())
		if out, err := exec.Command("cp", "--sparse=always", m.cfg.RootfsPath, tmp).CombinedOutput(); err != nil {
			return fmt.Errorf("copy rootfs: %w: %s", err, out)
		}
		m.tempRootfs = tmp
		rootfsPath = tmp
	}

	if m.cfg.Net != nil {
		if err := setupNetwork(m.cfg.Net); err != nil {
			return fmt.Errorf("network setup: %w", err)
		}
	}

	m.proc = exec.CommandContext(ctx, "firecracker", "--api-sock", m.cfg.SocketPath)
	setProcAttr(m.proc)
	m.proc.Stdin = nil

	if err := m.proc.Start(); err != nil {
		return fmt.Errorf("start firecracker: %w", err)
	}

	if err := m.waitForSocket(ctx); err != nil {
		m.proc.Process.Kill()
		return err
	}

	bootArgs := "console=ttyS0 reboot=k panic=1 pci=off"
	if m.cfg.Net != nil {
		// Kernel ip= format: client::gateway:netmask::iface:off:dns0:dns1
		bootArgs += fmt.Sprintf(" ip=%s::%s:255.255.255.0::eth0:off:8.8.8.8:8.8.4.4",
			m.cfg.Net.GuestIP, m.cfg.Net.HostIP)
	}

	type step struct {
		path string
		body any
	}
	steps := []step{
		{"/boot-source", BootSource{
			KernelImagePath: m.cfg.KernelPath,
			BootArgs:        bootArgs,
		}},
		{"/drives/rootfs", Drive{
			DriveID:      "rootfs",
			PathOnHost:   rootfsPath,
			IsRootDevice: true,
			IsReadOnly:   false,
		}},
		{"/vsock", Vsock{
			GuestCID: m.cfg.GuestCID,
			UDSPath:  m.cfg.VsockUDS,
		}},
	}

	if m.cfg.Net != nil {
		steps = append(steps, step{
			"/network-interfaces/eth0",
			NetworkInterface{
				IfaceID:     "eth0",
				GuestMAC:    m.cfg.Net.GuestMAC,
				HostDevName: m.cfg.Net.TAPName,
			},
		})
	}

	steps = append(steps, step{"/actions", InstanceAction{ActionType: "InstanceStart"}})

	for _, s := range steps {
		if err := m.client.put(s.path, s.body); err != nil {
			m.proc.Process.Kill()
			return err
		}
	}
	return nil
}

func (m *Machine) Stop() {
	if m.proc != nil && m.proc.Process != nil {
		m.proc.Process.Kill()
		m.proc.Wait()
	}
	os.Remove(m.cfg.SocketPath)
	os.Remove(m.cfg.VsockUDS)
	if m.cfg.Net != nil {
		teardownNetwork(m.cfg.Net)
	}
	if m.tempRootfs != "" {
		os.Remove(m.tempRootfs)
	}
}

func (m *Machine) waitForSocket(ctx context.Context) error {
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(m.cfg.SocketPath); err == nil {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(50 * time.Millisecond):
		}
	}
	return fmt.Errorf("firecracker socket %s did not appear within 5s", m.cfg.SocketPath)
}
