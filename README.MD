# Mini Sandbox

A Go orchestrator that boots ephemeral Firecracker microVMs on demand, executes untrusted code inside them over a vsock channel, and enforces network egress policies at the kernel level.
---

## What it does

- **Boots a microVM in Go** - drives the Firecracker REST API directly over a Unix socket using typed structs and raw `net/http`, no SDK dependency
- **Executes arbitrary commands in the guest** - a statically-compiled Go agent runs inside the VM, listens on an AF_VSOCK port, and returns `{stdout, stderr, exit_code}` as framed JSON
- **Enforces egress policies** - each VM gets a TAP network device and a dedicated iptables chain; `AllowedPorts` controls exactly which TCP/UDP ports the guest can reach outbound
- **Guarantees a clean slate** - the base rootfs image is never modified; each boot gets a sparse copy that is deleted on shutdown, so no state leaks between executions

---

## Architecture

```
┌─────────────────────────────────────────────────────┐
│  Host (WSL2 / Linux)                                 │
│                                                      │
│  go run main.go                                      │
│       │                                              │
│       ├─ spawns ──► firecracker (REST API over UDS)  │
│       │               └─ /tmp/fc.socket              │
│       │               └─ /tmp/fc-vsock.sock          │
│       │                                              │
│       ├─ PUT /boot-source   (kernel path + args)     │
│       ├─ PUT /drives/rootfs (ephemeral ext4 copy)    │
│       ├─ PUT /vsock         (CID=3, uds proxy)       │
│       ├─ PUT /network-interfaces/eth0 (TAP device)   │
│       └─ PUT /actions       (InstanceStart)          │
│                                                      │
│  iptables chain SB-TAP0                              │
│       RELATED,ESTABLISHED → ACCEPT                   │
│       tcp/udp dport 443   → ACCEPT  (HTTPS allowed)  │
│       tcp/udp dport 53    → ACCEPT  (DNS allowed)    │
│       everything else     → DROP                     │
│                                                      │
└───────────────────┬─────────────────────────────────┘
                    │ KVM hardware virtualization
┌───────────────────▼─────────────────────────────────┐
│  Guest microVM (Ubuntu 18.04, kernel 4.14.174)       │
│                                                      │
│  systemd starts agent on boot                        │
│  agent listens on AF_VSOCK port 52525                │
│                                                      │
│  ← {"command": ["uname", "-a"]}                      │
│  → {"stdout": "Linux ...", "exit_code": 0}           │
│                                                      │
│  eth0: 172.20.0.2/24  (gateway 172.20.0.1)           │
│  DNS:  8.8.8.8                                       │
└─────────────────────────────────────────────────────┘
```

**Host-to-guest communication** uses Firecracker's vsock proxy: the host dials a Unix domain socket (`uds_path`), sends `CONNECT <port>\n`, and gets back a `net.Conn` to the guest agent - no AF_VSOCK needed on the host side.

---

## Prerequisites

| Requirement | Notes |
|---|---|
| Linux (or WSL2 on Windows) | All Firecracker operations run inside WSL2 Ubuntu |
| `/dev/kvm` access | `sudo usermod -aG kvm $USER` or `sudo setfacl -m u:$USER:rw /dev/kvm` |
| Firecracker v1.16.0 | Binary at `/usr/local/bin/firecracker` |
| Go 1.24+ | Install in WSL2: `curl -fsSL https://go.dev/dl/go1.26.4.linux-amd64.tar.gz \| tar -C /usr/local -xz` |
| iptables | `sudo apt-get install -y iptables` |
| Guest assets | kernel + rootfs from the Firecracker quickstart S3 bucket (see Setup) |

---

## Running

The orchestrator needs root for TAP device creation and iptables. Run from the project directory as root (or with `sudo`):

```bash
export PATH=$PATH:/usr/local/go/bin:/usr/sbin:/sbin
go run main.go
```
---

## Key design decisions

**Vsock over serial.** AF_VSOCK gives a proper bidirectional stream between host and guest without touching the guest's filesystem or boot args beyond enabling the transport. The host side uses only stdlib - it dials Firecracker's Unix domain socket proxy and sends `CONNECT <port>\n`.

**Dedicated iptables chain per VM.** Using a named chain (`SB-TAP0`) instead of appending rules directly to FORWARD means teardown is a single flush+delete rather than tracking and reversing every individual rule. This pattern scales to a pool of concurrent VMs.

**Sparse copy for ephemeral rootfs.** `cp --sparse=always` detects zero regions in the ext4 image and skips writing them, making the per-boot copy fast (<1s for 300 MB) and disk-efficient. The alternative - device-mapper snapshots - is more production-grade but adds significant complexity for the same user-visible behaviour.

---

## What's next

- **Warm pool** - pre-boot a pool of VMs and assign on demand to eliminate cold-start latency
- **jailer** - run Firecracker inside Firecracker's own seccomp/chroot isolation wrapper for production-grade hardening
