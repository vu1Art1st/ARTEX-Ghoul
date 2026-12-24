//go:build !windows

package toolcatalog

import (
	"os"
	"os/exec"
	"syscall"
)

// configureProcessGroup puts a child in its own process group and makes context
// cancellation kill the whole group, so build/verify scripts cannot leave
// grandchildren behind.
func configureProcessGroup(cmd *exec.Cmd) {
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.Setpgid = true
	cmd.Cancel = func() error {
		if cmd.Process == nil {
			return nil
		}
		return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	}
}

// processCanSetCapabilities reports whether this process may run setcap.
// Capabilities are only applied when running as root; unprivileged installs
// skip them and report a warning in the status detail.
func processCanSetCapabilities() bool {
	return os.Geteuid() == 0
}
