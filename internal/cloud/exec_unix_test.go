//go:build !windows

package cloud

import (
	"bufio"
	"context"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// A program leads a session of its own, so it has no terminal, and the end of
// the context ends what it started, too.
func TestExecSession(t *testing.T) {
	pipe := filepath.Join(t.TempDir(), "held")
	if err := unix.Mkfifo(pipe, 0o600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ended := make(chan error, 1)
	go func() {
		_, _, err := oke.Exec(ctx, []string{"sh", "-c", `(echo $$; exec sleep 20) >"$1" & wait`, "sh", pipe})
		ended <- err
	}()
	held, err := os.Open(pipe) // waits until the other end is open
	if err != nil {
		t.Fatal(err)
	}
	defer held.Close()
	r := bufio.NewReader(held)
	line, _ := r.ReadString('\n')
	pid, err := strconv.Atoi(strings.TrimSpace(line))
	if err != nil {
		t.Fatal(err)
	}
	if sid, err := unix.Getsid(pid); err != nil || sid != pid {
		t.Errorf("program %d is in session %d, %v", pid, sid, err)
	}
	start := time.Now()
	cancel()
	_, _ = io.Copy(io.Discard, r) // waits until sleep has ended
	if took := time.Since(start); took > 10*time.Second {
		t.Errorf("what the program started went on for %s", took)
	}
	if err := <-ended; err == nil {
		t.Error("an ended program is no success")
	}
}
