package k8s

import (
	"os/exec"
	"syscall"
)

// stopWithCulture ends the command even when Culture is killed and cannot clean up.
func stopWithCulture(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGTERM}
}
