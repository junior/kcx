//go:build windows

package cloud

import (
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"unicode/utf16"
	"unicode/utf8"

	"golang.org/x/sys/windows"
)

// noTerminal does nothing: on Windows a program without a console would wait for
// an answer that cannot come.
func noTerminal(*exec.Cmd) {}

// quoteForScript puts the arguments in quotes that cmd.exe would act on, where the
// program is a script that cmd.exe runs, as az and gcloud are. The name of a
// resource group may hold a bracket, and so may that of the folder for temporary
// files. Go puts quotes round an argument with a space alone. One with a quote in
// it is refused: that would end the others, for cmd.exe.
func quoteForScript(cmd *exec.Cmd) {
	if ext := strings.ToLower(filepath.Ext(cmd.Path)); ext != ".cmd" && ext != ".bat" {
		return
	}
	line := make([]string, len(cmd.Args))
	acts := false
	for i, arg := range cmd.Args {
		if strings.Contains(arg, `"`) {
			cmd.Err = fmt.Errorf("%s is a script of cmd.exe, which kcx gives nothing with a quote in it: %s", filepath.Base(cmd.Path), arg)
			return
		}
		line[i] = syscall.EscapeArg(arg)
		if strings.ContainsAny(arg, "&()<>^|") && !strings.HasPrefix(line[i], `"`) {
			// With a space Go does it, and rightly where a backslash ends the argument.
			line[i] = `"` + strings.TrimPrefix(syscall.EscapeArg(" "+arg), `" `)
			acts = true
		}
	}
	if acts {
		cmd.SysProcAttr = &syscall.SysProcAttr{CmdLine: strings.Join(line, " ")}
	}
}

// asUTF8 gives what a tool wrote in UTF-8. The clouds' tools are programs in
// Python, which may write to kcx in the code page of the system.
func asUTF8(b []byte) []byte {
	if utf8.Valid(b) {
		return b
	}
	return fromCodePage(windows.GetACP(), b)
}

// fromCodePage gives text in a code page in UTF-8, or as it is where Windows
// cannot read it.
func fromCodePage(page uint32, b []byte) []byte {
	n, err := windows.MultiByteToWideChar(page, 0, &b[0], int32(len(b)), nil, 0)
	if err != nil {
		return b
	}
	wide := make([]uint16, n)
	if _, err := windows.MultiByteToWideChar(page, 0, &b[0], int32(len(b)), &wide[0], n); err != nil {
		return b
	}
	return []byte(string(utf16.Decode(wide)))
}
