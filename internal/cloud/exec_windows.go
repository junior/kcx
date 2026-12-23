//go:build windows

package cloud

import "os/exec"

// noTerminal does nothing: on Windows a program without a console would wait for
// an answer that cannot come.
func noTerminal(*exec.Cmd) {}
