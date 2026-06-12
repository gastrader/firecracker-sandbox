# Mini Sandbox

A Go orchestrator that boots ephemeral Firecracker microVMs on demand, executes untrusted code inside them over a vsock channel, and enforces network egress policies at the kernel level.
---

## What it does

- **Boots a microVM in Go** - drives the Firecracker REST API directly over a Unix socket using typed structs and raw `net/http`, no SDK dependency
- **Executes arbitrary commands in the guest** - a statically-compiled Go agent runs inside the VM, listens on an AF_VSOCK port, and returns `{stdout, stderr, exit_code}` as framed JSON
- **Enforces egress policies** - each VM gets a TAP network device and a dedicated iptables chain; `AllowedPorts` controls exactly which TCP/UDP ports the guest can reach outbound
- **Guarantees a clean slate** - the base rootfs is mounted read-only and shared across all VMs; each boot gets an isolated COW block device via dm-snapshot, deleted on shutdown, so no state leaks between executions
- **Content-addressed code layer cache** - user-supplied files are SHA-256 hashed and built into a cached ext4 image; identical deployments reuse the cached layer, skipping the build entirely

---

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
| e2fsprogs ≥ 1.43 | `sudo apt-get install -y e2fsprogs` — provides `mkfs.ext4 -d` for code layer builds |
| dm-snapshot kernel module | `sudo modprobe dm-snapshot` (per session, or persist via `/etc/modules-load.d/`) |
| Guest assets | kernel + rootfs from the Firecracker quickstart S3 bucket (see Setup) |

---

## Running

The orchestrator needs root for TAP device creation, iptables, loop devices, and dm-snapshot. Run from the project directory (must be on the native Linux filesystem — not `/mnt/c/`):

```bash
# Per-session setup
sudo setfacl -m u:$USER:rw /dev/kvm
sudo modprobe dm-snapshot

# Run
sudo env "PATH=$PATH" go run .

# Validate cache
ls -lh /var/cache/sandbox/
```

To make `dm-snapshot` load automatically on WSL2 restart:
```bash
echo dm-snapshot | sudo tee /etc/modules-load.d/dm-snapshot.conf
```

---

## Key design decisions

**Vsock over serial.** AF_VSOCK gives a proper bidirectional stream between host and guest without touching the guest's filesystem or boot args beyond enabling the transport. The host side uses only stdlib — it dials Firecracker's Unix domain socket proxy and sends `CONNECT <port>\n`.

**Dedicated iptables chain per VM.** Using a named chain (`SB-TAP0`) instead of appending rules directly to FORWARD means teardown is a single flush+delete rather than tracking and reversing every individual rule. This pattern scales to a pool of concurrent VMs.

**dm-snapshot for ephemeral rootfs.** The base `rootfs.ext4` is attached once as a read-only loop device and shared across all concurrent VMs — it is never copied. Each VM gets a sparse per-VM COW file (default 512 MiB, actual disk usage starts near zero) that device mapper exposes as a full read-write block device. Reads fall through to the base; writes go to the COW file. On shutdown the COW file is deleted. This replaces the previous `cp --sparse=always` approach and eliminates the per-boot copy of the base image entirely.

**Content-addressed code layer cache.** User-supplied files are SHA-256 hashed (sorted by path for determinism), then built into a small ext4 image via `mkfs.ext4 -d` and stored at `/var/cache/sandbox/<hash>.ext4`. Before the VM boots the cached image is loop-mounted and its files are copied into the COW snapshot, so the guest sees a single clean rootfs. Identical deployments skip the build entirely. An LRU eviction policy (keyed on inode atime, configurable max size) bounds total cache disk usage.

---

## What's next

- **Warm pool** - pre-boot a pool of VMs and assign on demand to eliminate cold-start latency
- **jailer** - run Firecracker inside Firecracker's own seccomp/chroot isolation wrapper for production-grade hardening
