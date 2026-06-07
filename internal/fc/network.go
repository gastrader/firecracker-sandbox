package fc

import (
	"fmt"
	"os/exec"
	"strconv"
	"strings"
)

// chainName uses a dedicated chain per TAP so teardown is a single flush+delete.
func chainName(tapName string) string {
	return "SB-" + strings.ToUpper(tapName)
}

// setupNetwork requires CAP_NET_ADMIN.
func setupNetwork(cfg *NetworkConfig) error {
	chain := chainName(cfg.TAPName)

	cmds := [][]string{
		{"ip", "tuntap", "add", cfg.TAPName, "mode", "tap"},
		{"ip", "addr", "add", cfg.HostIP + "/24", "dev", cfg.TAPName},
		{"ip", "link", "set", cfg.TAPName, "up"},
		{"sysctl", "-qw", "net.ipv4.ip_forward=1"},
		// Masquerade only this guest's traffic, not the whole subnet.
		{"iptables", "-t", "nat", "-A", "POSTROUTING",
			"-s", cfg.GuestIP + "/32", "-o", cfg.HostIface, "-j", "MASQUERADE"},
		{"iptables", "-N", chain},
		{"iptables", "-I", "FORWARD", "-i", cfg.TAPName, "-j", chain},
		{"iptables", "-I", "FORWARD", "-o", cfg.TAPName, "-j", chain},
		// Allow return traffic for connections the guest initiated.
		{"iptables", "-A", chain,
			"-m", "conntrack", "--ctstate", "RELATED,ESTABLISHED", "-j", "ACCEPT"},
	}

	if len(cfg.AllowedPorts) > 0 {
		for _, port := range cfg.AllowedPorts {
			p := strconv.Itoa(int(port))
			cmds = append(cmds,
				[]string{"iptables", "-A", chain,
					"-i", cfg.TAPName, "-p", "tcp", "--dport", p, "-j", "ACCEPT"},
				// UDP needed for DNS (port 53).
				[]string{"iptables", "-A", chain,
					"-i", cfg.TAPName, "-p", "udp", "--dport", p, "-j", "ACCEPT"},
			)
		}
		cmds = append(cmds,
			[]string{"iptables", "-A", chain, "-i", cfg.TAPName, "-j", "DROP"})
	} else {
		cmds = append(cmds,
			[]string{"iptables", "-A", chain, "-j", "ACCEPT"})
	}

	for _, args := range cmds {
		if out, err := exec.Command(args[0], args[1:]...).CombinedOutput(); err != nil {
			return fmt.Errorf("%s: %w\n%s", strings.Join(args, " "), err, strings.TrimSpace(string(out)))
		}
	}
	return nil
}

func teardownNetwork(cfg *NetworkConfig) {
	chain := chainName(cfg.TAPName)
	// Jump rules must be removed before the chain can be flushed and deleted.
	exec.Command("iptables", "-D", "FORWARD", "-i", cfg.TAPName, "-j", chain).Run()
	exec.Command("iptables", "-D", "FORWARD", "-o", cfg.TAPName, "-j", chain).Run()
	exec.Command("iptables", "-F", chain).Run()
	exec.Command("iptables", "-X", chain).Run()
	exec.Command("iptables", "-t", "nat", "-D", "POSTROUTING",
		"-s", cfg.GuestIP+"/32", "-o", cfg.HostIface, "-j", "MASQUERADE").Run()
	exec.Command("ip", "link", "del", cfg.TAPName).Run()
}
