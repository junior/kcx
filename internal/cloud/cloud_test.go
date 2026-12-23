package cloud

import (
	"context"
	"fmt"
	"io"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// The test binary stands in for a cloud's tool when this variable is set: it
// says what it read from standard input, on both outputs, and fails.
const actAsTool = "KCX_TEST_ACT_AS_TOOL"

func TestMain(m *testing.M) {
	if os.Getenv(actAsTool) != "" {
		in, _ := io.ReadAll(os.Stdin)
		fmt.Printf("out %d %s", len(in), strings.Join(os.Args[1:], " "))
		fmt.Fprint(os.Stderr, "err")
		os.Exit(3)
	}
	os.Exit(m.Run())
}

func TestExec(t *testing.T) {
	t.Setenv(actAsTool, "1")
	out, errb, err := Exec(context.Background(), []string{os.Args[0], "a", "b c"})
	if string(out) != "out 0 a b c" || string(errb) != "err" || err == nil || err.Error() != "exit status 3" {
		t.Fatalf("%q, %q, %v", out, errb, err)
	}
	if _, _, err := Exec(context.Background(), []string{"/nonexistent/kcx-test-tool"}); err == nil {
		t.Fatal("a tool that is not there is an error")
	}
}

func TestClouds(t *testing.T) {
	if ByName("oci") != oke || ByName("oke") != oke || ByKind("oke") != oke {
		t.Error("oci and oke are Oracle's")
	}
	if ByName("aws") != nil || ByName("") != nil || ByKind("oci") != nil || ByKind("command") != nil || ByKind("") != nil {
		t.Error("only what kcx knows is a cloud")
	}
}

func TestAccessCheck(t *testing.T) {
	for _, a := range []Access{{}, {Account: "DEFAULT"}, {Account: "my work.2"}, {Auth: "security_token"}, {Account: "x", Auth: "api_key"}} {
		if err := a.Check(); err != nil {
			t.Errorf("%v: %v", a, err)
		}
	}
	for _, a := range []Access{{Account: "--config-file"}, {Account: "-x"}, {Account: "a\nb"}, {Account: " a"}, {Account: "\x1b[31m"}, {Auth: "--debug"}, {Auth: "Security Token"}, {Auth: "x y"}} {
		if err := a.Check(); err == nil {
			t.Errorf("%q passes", a)
		}
	}
	for s, want := range map[string]bool{"us-chicago-1": true, "iad": true, "": false, "-x": false, "us-chicago-1,iad": false, "US": false, "a--b": false, "a-": false} {
		if ValidRegion(s) != want {
			t.Errorf("ValidRegion(%q) = %v", s, !want)
		}
	}
}

func TestSideBySide(t *testing.T) {
	var now, most, done atomic.Int32
	sideBySide(3*atOnce, func(int) {
		n := now.Add(1)
		for m := most.Load(); n > m && !most.CompareAndSwap(m, n); m = most.Load() {
		}
		time.Sleep(5 * time.Millisecond)
		now.Add(-1)
		done.Add(1)
	})
	if done.Load() != 3*atOnce || most.Load() > atOnce || most.Load() < 2 {
		t.Fatalf("%d done, %d at once", done.Load(), most.Load())
	}
	sideBySide(0, func(int) { t.Error("nothing to do") })
}
