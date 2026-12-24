//go:build windows

package cloud

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"golang.org/x/sys/windows"
)

// A script of cmd.exe in the form of az's gets its arguments as they are: there a
// bracket would end the block that the command stands in, and & begin another
// command.
func TestExecScript(t *testing.T) {
	t.Setenv(actAsTool, "1")
	t.Setenv("KCX_TEST_BINARY", os.Args[0])
	script := filepath.Join(t.TempDir(), "tool.cmd")
	if err := os.WriteFile(script, []byte(strings.Join([]string{
		`@IF EXIST "%~dp0\tool.cmd" (`,
		`  "%KCX_TEST_BINARY%" %*`,
		`) ELSE (`,
		`  echo Failed to load python executable.`,
		`  exit /b 1`,
		`)`, ``,
	}, "\r\n")), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{
		{"aks", "--name=shop", "--output=json"},
		{"--resource-group=my(group)", "--name=shop"},
		{"--account=x&echo y", "--account=x&echo"},
		{"--resource-group=a)", `--file=C:\a&b (c)\kubeconfig`, `C:\ends(in)\`, "--x=1<2>3|4^5"},
	} {
		out, errb, err := oke.Exec(context.Background(), append([]string{script}, args...))
		if want := "out 0 " + strings.Join(args, " "); string(out) != want || string(errb) != "err" || err == nil || err.Error() != "exit status 3" {
			t.Errorf("%q, %q, %v; want %q", out, errb, err, want)
		}
	}
	const quote = `--account=x"&echo y`
	if out, _, err := oke.Exec(context.Background(), []string{script, "list", quote}); len(out) != 0 || err == nil || !strings.HasSuffix(err.Error(), "nothing with a quote in it: "+quote) {
		t.Errorf("a quote: %q, %v", out, err)
	}
}

// Only a script needs that, and only where cmd.exe would act on something.
func TestQuoteForScript(t *testing.T) {
	line := func(path string, args ...string) string {
		cmd := oke.Command(context.Background(), append([]string{path}, args...))
		if cmd.SysProcAttr == nil {
			return ""
		}
		return cmd.SysProcAttr.CmdLine
	}
	for _, c := range []struct {
		path string
		args []string
		want string
	}{
		{`C:\x\az.cmd`, []string{"a(b)", "c d", "e"}, `C:\x\az.cmd "a(b)" "c d" e`},
		{`C:\x y\AZ.BAT`, []string{"a&b"}, `"C:\x y\AZ.BAT" "a&b"`},
		{`C:\x\az.cmd`, []string{"c d", "e"}, ""},
		{`C:\x\aws.exe`, []string{"a(b)"}, ""},
	} {
		if got := line(c.path, c.args...); got != c.want {
			t.Errorf("%s %q: %s, want %s", c.path, c.args, got, c.want)
		}
	}
}

// A tool may write in the code page of the system. In some, the second byte of a
// letter is a backslash, which JSON would read as an escape.
func TestFromCodePage(t *testing.T) {
	for _, c := range []struct {
		page     uint32
		in, want string
	}{
		{1252, "Produ\xe7\xe3o", "Produ\u00e7\u00e3o"},
		{932, "\x95\x5c\x8e\xa6", "\u8868\u793a"},
	} {
		if got := string(fromCodePage(c.page, []byte(c.in))); got != c.want {
			t.Errorf("%d: %q, want %q", c.page, got, c.want)
		}
	}
	for in, same := range map[string]bool{"": true, "web": true, "Produ\u00e7\u00e3o": true, "Produ\xe7\xe3o": false} {
		if got := string(asUTF8([]byte(in))); !utf8.ValidString(got) || got == in != same {
			t.Errorf("%q: %q", in, got)
		}
	}
}

func TestAnswerInCodePage(t *testing.T) {
	if page := windows.GetACP(); page != 1252 {
		t.Skipf("this system's code page is %d", page)
	}
	o := &lines{t: t, answers: map[string]any{accounts: `[{"id": "` + payg + `", "name": "Produ` + "\xe7\xe3" + `o"}]`, inSub(payg): "[]"}}
	if l, err := aks.List(context.Background(), o.run, Access{}, []string{"Produ\u00e7\u00e3o"}); err != nil || !slices.Equal(l.Places, []string{"Produ\u00e7\u00e3o"}) {
		t.Errorf("%+v, %v", l, err)
	}
	if got := aks.Failed([]byte("ERROR: N\xe3o.\n"), nil).Error(); got != "az: N\u00e3o" {
		t.Errorf("%q", got)
	}
}
