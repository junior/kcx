//go:build !windows

package cloud

import (
	"os/exec"
	"syscall"
)

// noTerminal starts the program in a session of its own, where /dev/tty cannot
// be opened: several run at once, and each would ask there. No Ctrl-C reaches it
// there either, so the context ends all of the session, as with a script that
// runs the tool.
func noTerminal(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
}
