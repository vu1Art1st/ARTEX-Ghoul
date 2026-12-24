//go:build windows

package toolcatalog

import "os/exec"

func configureProcessGroup(cmd *exec.Cmd) {}

func processCanSetCapabilities() bool { return false }
