package fc

type Config struct {
	SocketPath string // e.g. /tmp/fc.socket
	KernelPath string // must be absolute — relative paths cause API 400
	RootfsPath string // must be absolute — relative paths cause API 400
	VsockUDS   string // host-side Unix socket Firecracker creates for vsock proxy
	GuestCID   uint32 // 3 is conventional for a single VM
	Ephemeral  bool   // boot from a sparse copy; base image is never modified
	Net        *NetworkConfig // nil = no guest networking
}

type NetworkConfig struct {
	TAPName      string
	HostIP       string
	GuestIP      string
	GuestMAC     string
	HostIface    string   // outbound interface for NAT, e.g. "eth0"
	AllowedPorts []uint16 // TCP+UDP ports the guest may reach outbound; nil = unrestricted
}

type BootSource struct {
	KernelImagePath string `json:"kernel_image_path"`
	BootArgs        string `json:"boot_args"`
}

type Drive struct {
	DriveID      string `json:"drive_id"`
	PathOnHost   string `json:"path_on_host"`
	IsRootDevice bool   `json:"is_root_device"`
	IsReadOnly   bool   `json:"is_read_only"`
}

type Vsock struct {
	GuestCID uint32 `json:"guest_cid"`
	UDSPath  string `json:"uds_path"`
}

type InstanceAction struct {
	ActionType string `json:"action_type"`
}

type NetworkInterface struct {
	IfaceID     string `json:"iface_id"`
	GuestMAC    string `json:"guest_mac"`
	HostDevName string `json:"host_dev_name"`
}

type InstanceInfo struct {
	ID         string `json:"id"`
	State      string `json:"state"`
	VMMVersion string `json:"vmm_version"`
}