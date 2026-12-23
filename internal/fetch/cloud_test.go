package fetch

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/junior/kcx/v2/internal/profile"
)

// fakeOCI stands in for Oracle's command line: it keeps its arguments and what
// it read, and writes a kubeconfig to --file, or fails the way FAKE_OCI says.
const fakeOCI = `#!/bin/sh
printf '%s\n' "$@" >> "$FAKE_ARGS"
out=""
while [ $# -gt 0 ]; do [ "$1" = --file ] && out="$2"; shift; done
echo "Warning: To increase security of your API key, add a label" >&2
[ -z "$(cat)" ] || { echo "ERROR: something on standard input" >&2; exit 1; }
case "$FAKE_OCI" in
  refused) printf 'ServiceError:\n{\n    "code": "NotAuthenticated",\n    "message": "The sign-in was refused.",\n    "status": 401\n}\n' >&2; exit 1 ;;
  unreadable) echo "Error parsing configuration file x"; exit 0 ;;
esac
cat > "$out" <<END
apiVersion: v1
kind: Config
clusters:
- name: c
  cluster: {server: https://192.0.2.1:6443}
END
echo "New config written to the Kubeconfig file $out"
`

func TestCloudFetch(t *testing.T) {
	needsPOSIX(t)
	dir := t.TempDir()
	argsFile := filepath.Join(dir, "args")
	if err := os.WriteFile(filepath.Join(dir, "oci"), []byte(fakeOCI), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	prof := filepath.Join(dir, "cloud.toml")
	if err := os.WriteFile(prof, []byte(`
[provider.oci]
kind    = "oke"
account = "work"
[group.oci]
provider = "oci"
[cluster.api]
group = "oci"
id    = "ocid1.cluster.oc1.iad.aaaamadeup"
`), 0o600); err != nil {
		t.Fatal(err)
	}
	set, err := profile.Load([]string{prof})
	if err != nil {
		t.Fatal(err)
	}
	c, _ := set.Lookup("api")
	for _, tc := range []struct{ mode, err string }{
		{"", ""},
		{"refused", "oci: The sign-in was refused (401 NotAuthenticated); sign in with oci setup config (an API key) or oci session authenticate (a browser, used with --auth security_token); nothing was imported"},
		{"unreadable", "no kubeconfig came: oci: Error parsing configuration file x"},
	} {
		_ = os.Remove(argsFile)
		var out, errb bytes.Buffer
		r := &Runner{Stdin: strings.NewReader("typed by someone\n"), Stdout: &out, Stderr: &errb, Interactive: true, SecretCache: true,
			Getenv:  func(string) string { return "" },
			Environ: []string{"PATH=" + os.Getenv("PATH"), "FAKE_ARGS=" + argsFile, "FAKE_OCI=" + tc.mode}}
		file := filepath.Join(dir, "kubeconfig")
		err := r.Fetch(context.Background(), Request{Set: set, Cluster: c, Out: file})
		if msg := errText(err); msg != tc.err {
			t.Errorf("%q: %q, want %q", tc.mode, msg, tc.err)
		}
		if out.Len() != 0 || errb.String() != "kcx: fetching api (Oracle Cloud, us-ashburn-1)\n" {
			t.Errorf("%q: the tool's own talk is not the user's: %q, %q", tc.mode, out.String(), errb.String())
		}
		args, _ := os.ReadFile(argsFile)
		if got := strings.Join(strings.Fields(string(args)), " "); got != "ce cluster create-kubeconfig --cluster-id ocid1.cluster.oc1.iad.aaaamadeup --region us-ashburn-1 --file "+file+" --token-version 2.0.0 --kube-endpoint PUBLIC_ENDPOINT --with-auth-context --profile work --max-retries 3" {
			t.Errorf("%q: run once, with: %s", tc.mode, got)
		}
		if info, err := os.Stat(file); (err == nil) != (tc.err == "") || err == nil && info.Mode().Perm() != 0o600 {
			t.Errorf("%q: the kubeconfig: %v, %v", tc.mode, info, err)
		}
	}
}

func errText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

// The line before a fetch names what the profile gives, and no empty user.
func TestOrigin(t *testing.T) {
	p, c := &profile.Provider{Kind: "command"}, &profile.Cluster{Name: "x"}
	for _, tc := range []struct{ host, user, want string }{
		{"x.example", "jane", " (x.example, user jane)"},
		{"x.example", "", " (x.example)"},
		{"", "jane", " (user jane)"},
		{"", "", ""},
	} {
		if got := origin(p, c, tc.host, tc.user); got != tc.want {
			t.Errorf("%q %q: %q, want %q", tc.host, tc.user, got, tc.want)
		}
	}
}
