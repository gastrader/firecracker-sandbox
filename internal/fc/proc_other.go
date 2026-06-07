//go:build !linux

package fc

import "os/exec"

func setProcAttr(cmd *exec.Cmd) {}
