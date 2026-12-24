package cli

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"
)

// TestMain lets the test binary stand in for a command, or a shell, that kcx
// starts, on any system: with KCX_TEST_GET set it only reads that path from the
// cluster its KUBECONFIG names and prints the status of the answer.
func TestMain(m *testing.M) {
	if path := os.Getenv("KCX_TEST_GET"); path != "" {
		fmt.Println(statusOf(path))
		return
	}
	os.Exit(m.Run())
}

func statusOf(path string) string {
	// Only the files kcx names: the default rules would fall back to the real ones.
	rules := &clientcmd.ClientConfigLoadingRules{Precedence: filepath.SplitList(os.Getenv("KUBECONFIG"))}
	cfg, err := clientcmd.NewNonInteractiveDeferredLoadingClientConfig(rules, nil).ClientConfig()
	if err != nil {
		return err.Error()
	}
	client, err := rest.HTTPClientFor(cfg)
	if err != nil {
		return err.Error()
	}
	resp, err := client.Get(cfg.Host + path)
	if err != nil {
		return err.Error()
	}
	defer resp.Body.Close()
	return fmt.Sprintf("answered %d", resp.StatusCode)
}

// Each way into the read-only proxy refuses to read Secrets, and --secrets lets
// it; a command or a shell with the real credentials reads them as before.
func TestSecretsNeedTheOption(t *testing.T) {
	var asked atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/secrets/key") {
			asked.Add(1)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, "{}")
	}))
	defer server.Close()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	e, l := fixture(t)
	profiles := filepath.Join(t.TempDir(), "profiles")
	if err := os.MkdirAll(profiles, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(profiles, "acme.toml"), []byte(`[provider.acme]
command = ["no-such-program-kcx", "{out}"]
[group.production]
provider = "acme"
readonly = true
[cluster.prod1]
group = "production"
`), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, n := range []string{"alpha", "prod1"} {
		writeKubeconfig(t, l.PermFile(n), n, n, n, server.URL, "")
	}
	e["KCX_PROFILES"], e["SHELL"] = profiles, self
	t.Setenv("KCX_TEST_GET", "/api/v1/namespaces/default/secrets/key")
	const (
		shellWithout = "reads work, except of Secrets; writes, exec, attach, port-forward and cp are refused by a local proxy"
		shellWith    = "reads work, Secrets included; writes, exec, attach, port-forward and cp are refused by a local proxy"
	)
	for _, c := range []struct {
		args string // {} is the command; without it kcx opens a shell
		read bool
		says string
	}{
		{"-r alpha -- {}", false, "read-only run on alpha (READ-ONLY)\n"},
		{"-r alpha --secrets -- {}", true, "read-only run on alpha (READ-ONLY), Secrets included\n"},
		{"-r --secrets alpha -n team -- {}", true, "read-only run on alpha (READ-ONLY), Secrets included\n"},
		{"--readonly alpha -- {}", false, "read-only run on alpha (READ-ONLY)\n"},
		{"run prod1 -- {}", false, "read-only run on prod1 (READ-ONLY)\n"},
		{"run prod1 --secrets -- {}", true, "read-only run on prod1 (READ-ONLY), Secrets included\n"},
		// With the real credentials the option changes nothing.
		{"run prod1 --rw -- {}", true, ""},
		{"run prod1 --rw --secrets -- {}", true, ""},
		{"run alpha -- {}", true, ""},
		{"run alpha --secrets -- {}", true, ""},
		{"-r alpha", false, shellWithout},
		{"-r alpha --secrets", true, shellWith},
		{"shell prod1", false, shellWithout},
		{"shell prod1 --secrets", true, shellWith},
		{"shell prod1 --rw", true, "kcx shell for prod1"},
		{"shell alpha --secrets", true, "kcx shell for alpha"},
	} {
		args := strings.Fields(c.args)
		if args[len(args)-1] == "{}" {
			args[len(args)-1] = self
		}
		asked.Store(0)
		code, out, errs := runKcx(t, e, args...)
		want, times := "answered 403\n", int32(0)
		if c.read {
			want, times = "answered 200\n", 1
		}
		if code != 0 || !strings.Contains(out, want) || asked.Load() != times || !strings.Contains(out+errs, c.says) {
			t.Errorf("kcx %s: %d, reached the cluster %d times, want %q and %q\n%s%s", c.args, code, asked.Load(), want, c.says, out, errs)
		}
	}
	// Nor can what runs inside a read-only shell get at them through kcx: there it
	// starts nothing, with the option or without the proxy.
	inside := env{"HOME": e["HOME"], "KCX_PROFILES": profiles, "SHELL": self, EnvRO: "alpha (READ-ONLY)"}
	asked.Store(0)
	for _, args := range []string{"-r alpha --secrets -- {}", "--readonly alpha --secrets -- {}", "run alpha -- {}", "run prod1 --rw -- {}", "run prod1 --secrets -- {}", "shell alpha", "shell prod1 --rw", "-s alpha", "alpha"} {
		words := strings.Fields(args)
		if words[len(words)-1] == "{}" {
			words[len(words)-1] = self
		}
		if code, out, errs := runKcx(t, inside, words...); code != 1 || out != "" || !strings.Contains(errs, "this is a READ-ONLY shell for alpha (READ-ONLY)") || asked.Load() != 0 {
			t.Errorf("kcx %s inside a read-only shell: %d %q %q", args, code, out, errs)
		}
	}
	// The usage names the option.
	for args, want := range map[string]string{
		"run alpha --secrets": "kcx run NAME [-n NS] [--rw] [--secrets] -- COMMAND...",
		"shell a b":           "kcx shell [NAME] [-n NS] [--rw] [--secrets]",
		"-r a b":              "kcx -r [NAME] [-n NS] [--secrets] [-- COMMAND...]",
		"-r alpha --secret":   "unknown option --secret",
	} {
		if code, _, errs := runKcx(t, e, strings.Fields(args)...); code != 2 || !strings.Contains(errs, want+"\n") {
			t.Errorf("kcx %s: %d %q, want %q", args, code, errs, want)
		}
	}
	for args, want := range map[string]string{
		"run alpha":            "-n\n--rw\n--secrets\n",
		"shell alpha -n team":  "-n\n--rw\n--secrets\n",
		"-r alpha":             "-n\n--secrets\n",
		"-r":                   "alpha\nbeta\nprod1\n",
		"-r --secrets":         "alpha\nbeta\nprod1\n-n\n--secrets\n",
		"run -n team":          "alpha\nbeta\nprod1\n-n\n--rw\n--secrets\n",
		"-r alpha -n":          "",
		"run alpha -- kubectl": "",
	} {
		if code, out, _ := runKcx(t, e, append([]string{"__complete"}, strings.Fields(args)...)...); code != 0 || out != want {
			t.Errorf("kcx %s TAB: %d %q, want %q", args, code, out, want)
		}
	}
}
