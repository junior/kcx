package fetch

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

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
  slow) exec sleep 30 ;;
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

	// It has the time that a provider's command has.
	text, _ := os.ReadFile(prof)
	if err := os.WriteFile(prof, bytes.Replace(text, []byte(`account = "work"`), []byte(`timeout = "300ms"`), 1), 0o600); err != nil {
		t.Fatal(err)
	}
	if set, err = profile.Load([]string{prof}); err != nil {
		t.Fatal(err)
	}
	c, _ = set.Lookup("api")
	r := &Runner{Stdin: strings.NewReader(""), Stdout: io.Discard, Stderr: io.Discard, Getenv: func(string) string { return "" },
		Environ: []string{"PATH=" + os.Getenv("PATH"), "FAKE_ARGS=" + argsFile, "FAKE_OCI=slow"}}
	start := time.Now()
	err = r.Fetch(context.Background(), Request{Set: set, Cluster: c, Out: filepath.Join(dir, "kubeconfig")})
	if took := time.Since(start); errText(err) != "oci timed out after 300ms" || took > 10*time.Second {
		t.Errorf("after %s: %v", took, err)
	}
}

// fakeAWS stands in for aws, which looks for a cluster's name in the account it
// signs in to, and might ask for a command's options where it is set up so.
const fakeAWS = `#!/bin/sh
[ "$AWS_CLI_AUTO_PROMPT $AWS_CLI_ERROR_FORMAT" = "off legacy" ] || { echo "it asks" >&2; exit 1; }
for a in "$@"; do case "$a" in --kubeconfig=*) out="${a#*=}" ;; esac; done
printf '{"apiVersion": "v1", "kind": "Config", "clusters": [{"name": "arn:aws:eks:us-west-2:%s:cluster/web", "cluster": {"server": "https://192.0.2.1"}}]}' "$FAKE_ACCOUNT" > "$out"
echo "Added new context to $out"
`

// A kubeconfig for a cluster of the same name in another account is refused.
func TestCloudFetchAnotherAccount(t *testing.T) {
	needsPOSIX(t)
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "aws"), []byte(fakeAWS), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	prof := filepath.Join(dir, "cloud.toml")
	if err := os.WriteFile(prof, []byte(`
[provider.aws]
kind = "eks"
[group.aws]
provider = "aws"
[cluster.web]
group = "aws"
id    = "arn:aws:eks:us-west-2:111122223333:cluster/web"
`), 0o600); err != nil {
		t.Fatal(err)
	}
	set, err := profile.Load([]string{prof})
	if err != nil {
		t.Fatal(err)
	}
	c, _ := set.Lookup("web")
	for account, want := range map[string]string{
		"111122223333": "",
		"444455556666": "aws: it signs in to account 444455556666, and the cluster is in 111122223333; a profile of aws's for that account goes in --account, or in the account key of the provider; nothing was imported",
	} {
		var out, errb bytes.Buffer
		r := &Runner{Stdin: strings.NewReader(""), Stdout: &out, Stderr: &errb, Getenv: func(string) string { return "" },
			Environ: []string{"PATH=" + os.Getenv("PATH"), "FAKE_ACCOUNT=" + account, "AWS_CLI_AUTO_PROMPT=on"}}
		err := r.Fetch(context.Background(), Request{Set: set, Cluster: c, Out: filepath.Join(dir, "kubeconfig")})
		if errText(err) != want || out.Len() != 0 || errb.String() != "kcx: fetching web (AWS, us-west-2)\n" {
			t.Errorf("%s: %v, %q, %q", account, err, out.String(), errb.String())
		}
	}
}

// fakeGcloud writes to the file that KUBECONFIG names, as gcloud does, and says on
// its first line how it was run.
const fakeGcloud = `#!/bin/sh
cat > "$KUBECONFIG" <<END
# $CLOUDSDK_CORE_DISABLE_PROMPTS $CLOUDSDK_CORE_VERBOSITY $*
apiVersion: v1
kind: Config
clusters: [{name: gke_shop_us-east1_web, cluster: {server: "https://203.0.113.10"}}]
contexts: [{name: gke_shop_us-east1_web, context: {cluster: gke_shop_us-east1_web, user: gke_shop_us-east1_web}}]
current-context: gke_shop_us-east1_web
users: [{name: gke_shop_us-east1_web, user: {exec: {apiVersion: client.authentication.k8s.io/v1beta1, command: gke-gcloud-auth-plugin, provideClusterInfo: true}}}]
END
echo "kubeconfig entry generated for web." >&2
`

// gcloud takes its file from KUBECONFIG, and leaves the account out of it: kcx has
// kubectl sign in with the one the profile names.
func TestCloudFetchKeepsTheAccount(t *testing.T) {
	needsPOSIX(t)
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "gcloud"), []byte(fakeGcloud), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	prof, out := filepath.Join(dir, "cloud.toml"), filepath.Join(dir, "kubeconfig")
	for account, want := range map[string]string{
		"":                               "# 1 warning container clusters get-credentials web --location=us-east1 --project=shop\n",
		"account = \"jane@example.com\"": "      - --account=jane@example.com\n",
	} {
		if err := os.WriteFile(prof, []byte("[provider.gcp]\nkind = \"gke\"\n"+account+"\n[group.gcp]\nprovider = \"gcp\"\n[cluster.web]\ngroup = \"gcp\"\nid = \"projects/shop/locations/us-east1/clusters/web\"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		set, err := profile.Load([]string{prof})
		if err != nil {
			t.Fatal(err)
		}
		c, _ := set.Lookup("web")
		var said, errb bytes.Buffer
		r := &Runner{Stdin: strings.NewReader(""), Stdout: &said, Stderr: &errb, Getenv: func(string) string { return "" },
			Environ: []string{"PATH=" + os.Getenv("PATH"), "CLOUDSDK_CORE_VERBOSITY=none", "KUBECONFIG=/nosuch"}}
		if err := r.Fetch(context.Background(), Request{Set: set, Cluster: c, Out: out}); err != nil || said.Len() != 0 || errb.String() != "kcx: fetching web (Google Cloud, us-east1)\n" {
			t.Errorf("%s: %v, %q, %q", account, err, said.String(), errb.String())
		}
		if got, _ := os.ReadFile(out); !strings.Contains(string(got), want) {
			t.Errorf("%s: no %q in\n%s", account, want, got)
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
