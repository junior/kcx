package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/junior/kcx/v2/internal/cloud"
	"github.com/junior/kcx/v2/internal/layout"
	"github.com/junior/kcx/v2/internal/profile"
)

const (
	chicago = "ocid1.cluster.oc1.us-chicago-1.aaaa"
	ashburn = "ocid1.cluster.oc1.iad.bbbb" // the region's code, as its ids carry it
)

// fakeCloud stands in for oci in memory: its clusters, by the region their ids
// name, and the regions and ids that fail, each with the message it fails with.
type fakeCloud struct {
	clusters []fakeCluster
	regions  []string // the account's, in order; the clusters' when nil
	fails    map[string]string
	meantime func() // what else happens on the machine while a call runs
	mu       sync.Mutex
	calls    []string
}

type fakeCluster struct {
	id, name, state string // ACTIVE when no state is given
	private         bool
}

func (f *fakeCloud) run(_ context.Context, args []string) ([]byte, []byte, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, strings.Join(args, " "))
	if f.meantime != nil {
		f.meantime()
	}
	option := func(name string) string { return args[slices.Index(args, name)+1] }
	state := func(c fakeCluster) string {
		if c.state == "" {
			return "ACTIVE"
		}
		return c.state
	}
	regionOf := func(c fakeCluster) string { r, _ := cloud.ByName("oci").Parse(c.id); return r.Where }
	answer := func(asked string, data any) ([]byte, []byte, error) {
		if msg := f.fails[asked]; msg != "" {
			return nil, []byte(msg), errors.New("exit status 1")
		}
		out, err := json.Marshal(map[string]any{"data": data})
		return out, nil, err
	}
	switch args[1] + " " + args[2] {
	case "iam region-subscription":
		regions := f.regions
		if regions == nil {
			for _, c := range f.clusters {
				if !slices.Contains(regions, regionOf(c)) {
					regions = append(regions, regionOf(c))
				}
			}
		}
		var data []map[string]string
		for _, r := range regions {
			data = append(data, map[string]string{"region-name": r, "status": "READY"})
		}
		return answer("regions", data)
	case "search resource":
		items := []map[string]string{}
		for _, c := range f.clusters {
			if regionOf(c) == option("--region") {
				items = append(items, map[string]string{"identifier": c.id, "display-name": c.name, "lifecycle-state": state(c)})
			}
		}
		return answer(option("--region"), map[string]any{"items": items})
	case "ce cluster":
		id := option("--cluster-id")
		for _, c := range f.clusters {
			if c.id == id {
				endpoints := map[string]string{"private-endpoint": "10.0.0.5:6443"}
				if !c.private {
					endpoints["public-endpoint"] = "192.0.2.1:6443"
				}
				return answer(id, map[string]any{"id": id, "name": c.name, "lifecycle-state": state(c), "endpoints": endpoints})
			}
		}
		return nil, []byte("ServiceError:\n{\n  \"code\": \"NotAuthorizedOrNotFound\", \"message\": \"Not found.\", \"status\": 404\n}\n"), errors.New("exit status 1")
	}
	return nil, nil, errors.New("the fake has no answer for " + strings.Join(args, " "))
}

// cloudFixture is a sandbox where every cloud's tool is found and the picker is
// the menu.
func cloudFixture(t *testing.T) (env, layout.Layout) {
	t.Helper()
	e, l := fixture(t)
	old := lookPath
	lookPath = func(name string) (string, error) {
		if slices.ContainsFunc(cloud.All, func(cl *cloud.Cloud) bool { return cl.Tool == name }) {
			return "/fake/" + name, nil
		}
		return "", os.ErrNotExist
	}
	t.Cleanup(func() { lookPath = old })
	writeTestFile(t, l.Config, "[settings]\npicker = \"plain\"\nprobe = false\n")
	e["NO_COLOR"] = "1"
	return e, l
}

func writeTestFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func readTestFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// result is what one kcx cloud did: its outputs, what the menu showed, and its
// error's text, with a usage error marked.
type result struct{ out, errs, shown, err string }

const noTerminal = "no terminal"

// kcx runs kcx cloud against the fake, with a person who types in, or no
// terminal at all.
func (f *fakeCloud) kcx(e env, l layout.Layout, in string, args ...string) result {
	return kcxCloud(f.run, e, l, in, args...)
}

func kcxCloud(run cloud.Run, e env, l layout.Layout, in string, args ...string) result {
	var out, errb, shown bytes.Buffer
	a := &App{stdin: strings.NewReader(""), stdout: &out, stderr: &errb, getenv: e.get, lay: l, cloudRun: run}
	if in != noTerminal {
		term := typed{strings.NewReader(in), &shown}
		a.term = func() (io.ReadWriteCloser, error) { return term, nil }
	}
	r := result{}
	if err := a.run(append([]string{"cloud"}, args...)); err != nil {
		r.err = err.Error()
		if ue := (usageError{}); errors.As(err, &ue) {
			r.err = "usage: " + r.err
		}
	}
	r.out, r.errs, r.shown = out.String(), errb.String(), shown.String()
	return r
}

func loadProfiles(t *testing.T, sources ...string) *profile.Set {
	t.Helper()
	files, err := profile.Files(sources)
	if err != nil {
		t.Fatal(err)
	}
	set, err := profile.Load(files)
	if err != nil {
		t.Fatal(err)
	}
	return set
}

// kcx cloud oci: the clusters in every region, the ones marked in cloud.toml.
// The next time those are marked as kcx's, and a new one goes to the file's end.
func TestCloudMarkAndAdd(t *testing.T) {
	e, l := cloudFixture(t)
	f := &fakeCloud{clusters: []fakeCluster{{id: chicago + "1", name: "oke-lab"}, {id: ashburn + "1", name: "demo-east"}, {id: ashburn + "2", name: "old-lab", state: "UPDATING"}}}
	r := f.kcx(e, l, "3 1\n", "oci")
	path := filepath.Join(l.Profiles, "cloud.toml")
	want := "kcx: added oke-lab, old-lab to " + path + "\nkcx: kcx NAME switches to one of them, and fetches it the first time\n"
	if r.err != "" || r.out != want || r.errs != "kcx: asking Oracle Cloud for its clusters\n" {
		t.Fatalf("%+v", r)
	}
	if want := "Oracle Cloud (OKE): 3 clusters in 2 regions\n  1) oke-lab    us-chicago-1  active\n  2) demo-east  us-ashburn-1  active\n  3) old-lab    us-ashburn-1  updating\nSelect 1-3, several as 1 2 or 1-2, a = all (Enter = cancel): "; r.shown != want {
		t.Errorf("the menu shows\n%s\nwant\n%s", r.shown, want)
	}
	first := `# The clusters kcx cloud added, each by its id in its cloud. Edit it as you like:
# kcx only adds to the end. kcx before 2.3.0 cannot read this file, and then loads
# no profile at all.

[provider.oci]
kind = "oke"

[group.oci]
label    = "Oracle Cloud (OKE)"
color    = "cyan"
provider = "oci"

[cluster.oke-lab]
group = "oci"
site  = "us-chicago-1"
id    = "` + chicago + `1"

[cluster.old-lab]
group = "oci"
site  = "us-ashburn-1"
id    = "` + ashburn + `2"
`
	if got := readTestFile(t, path); got != first {
		t.Fatalf("cloud.toml:\n%s\nwant\n%s", got, first)
	}
	if runtime.GOOS != "windows" {
		file, _ := os.Stat(path)
		dir, _ := os.Stat(l.Profiles)
		if file.Mode().Perm() != 0o600 || dir.Mode().Perm() != 0o700 {
			t.Errorf("a new file is private: %v in %v", file.Mode(), dir.Mode())
		}
	}

	f.clusters = append(f.clusters, fakeCluster{id: ashburn + "3", name: "new", private: true, state: "CREATING"})
	r = f.kcx(e, l, "4\n", "oke") // the other name of the same cloud
	if !strings.Contains(r.shown, "  1) oke-lab    us-chicago-1  active    in kcx already\n") || !strings.Contains(r.shown, "  3) new        us-ashburn-1  creating\n") {
		t.Errorf("the second menu:\n%s", r.shown)
	}
	if r.err != "" || !strings.HasPrefix(r.errs, "kcx: asking") || !strings.HasSuffix(r.errs, "kcx: in kcx already: old-lab ("+path+")\n") || r.out != "" {
		t.Errorf("marking one that kcx has: %+v", r)
	}
	r = f.kcx(e, l, "3\n", "oci", "--readonly")
	want = "kcx: added new to " + path + "\nkcx: new has no public endpoint: it answers only from inside its network\n" +
		"kcx: new may not be ready: Oracle Cloud calls it creating\nkcx: kcx new switches to it, and fetches it the first time\n"
	if r.err != "" || r.out != want {
		t.Errorf("%+v", r)
	}
	second := first + `
[cluster.new]
group    = "oci"
site     = "us-ashburn-1"
id       = "` + ashburn + `3"
endpoint = "private"
readonly = true
`
	if got := readTestFile(t, path); got != second {
		t.Fatalf("only the end grows:\n%s\nwant\n%s", got, second)
	}
	set := loadProfiles(t, l.Profiles)
	c := set.Clusters["new"]
	if !set.Readonly(c) || set.Readonly(set.Clusters["oke-lab"]) || strings.Join(set.InGroup("oci"), " ") != "oke-lab old-lab new" {
		t.Errorf("the profiles as they load: %v", set.InGroup("oci"))
	}
	if r = f.kcx(e, l, "\n", "oci"); r.err != "" || r.out != "" || readTestFile(t, path) != second {
		t.Errorf("Enter cancels: %+v", r)
	}
}

// Without a terminal and with nothing named, the list and no change.
func TestCloudList(t *testing.T) {
	e, l := cloudFixture(t)
	f := &fakeCloud{clusters: []fakeCluster{{id: chicago + "1", name: "Web (prod)\x1b[31m"}, {id: ashburn + "1", name: "api"}}}
	r := f.kcx(e, l, noTerminal, "oci")
	want := "NAME          REGION        STATE   IN-KCX  ID                                    CLOUD-NAME\n" +
		"Web-prod-31m  us-chicago-1  active  -       " + chicago + "1  Web (prod)\\x1b[31m\n" +
		"api           us-ashburn-1  active  -       " + ashburn + "1           api\n"
	if r.err != "" || r.out != want || !strings.HasSuffix(r.errs, "kcx: nothing was added, since there is no terminal to ask on: name the clusters, or give --all\n") {
		t.Errorf("%+v\nwant\n%s", r, want)
	}
	if _, err := os.Stat(l.Profiles); err == nil {
		t.Error("a list writes nothing")
	}
	if r := f.kcx(e, l, noTerminal, "oci", "--all"); r.err != "" {
		t.Fatalf("%+v", r)
	}
	// With every cluster in kcx there is nothing to ask, on a terminal either.
	r = f.kcx(e, l, "1\n", "oci")
	want = "NAME          REGION        STATE   IN-KCX  CLOUD-NAME\n" +
		"Web-prod-31m  us-chicago-1  active  yes     Web (prod)\\x1b[31m\n" +
		"api           us-ashburn-1  active  yes     api\n"
	if r.err != "" || r.out != want || r.shown != "" || !strings.HasSuffix(r.errs, "kcx: nothing to add: kcx has every cluster listed\n") {
		t.Errorf("%+v\nwant\n%s", r, want)
	}
	if r := f.kcx(e, l, noTerminal, "oci", "--all"); r.err != "" || r.out != "" || r.errs != "kcx: asking Oracle Cloud for its clusters\nkcx: nothing to add: kcx has every cluster listed\n" {
		t.Errorf("--all again: %+v", r)
	}
	empty := &fakeCloud{regions: []string{"us-chicago-1", "us-ashburn-1"}}
	if r := empty.kcx(env{"HOME": t.TempDir()}, l, noTerminal, "oci", "--region", "us-chicago-1"); r.err != "" || !strings.HasSuffix(r.errs, "kcx: Oracle Cloud lists no cluster in us-chicago-1; for one whose id you have: kcx cloud oci ID\n") {
		t.Errorf("no cluster: %+v", r)
	}
}

// By name: kcx's own name for it first, then the cloud's, then either in another
// case. A name the cloud has twice is not guessed at.
func TestCloudByName(t *testing.T) {
	f := &fakeCloud{clusters: []fakeCluster{{id: chicago + "1", name: "web"}, {id: ashburn + "1", name: "web"}, {id: ashburn + "2", name: "My API"}, {id: ashburn + "3", name: "web-us-ashburn-1"},
		{id: chicago + "4", name: "Db"}, {id: ashburn + "4", name: "db"}}}
	for _, c := range []struct{ name, added, err string }{
		{"db", "db-us-ashburn-1", ""}, // not Db
		{"DB", "", "Oracle Cloud has 2 clusters named DB: name the one you mean, Db-us-chicago-1 or db-us-ashburn-1"},
		{"web-us-chicago-1", "web-us-chicago-1", ""},
		{"My-API", "My-API", ""},
		{"My API", "My-API", ""},
		{"my api", "My-API", ""},
		{"MY-API", "My-API", ""},
		{"web-us-ashburn-1", "web-us-ashburn-1", ""}, // the one the cloud calls so
		{"web", "", "Oracle Cloud has 2 clusters named web: name the one you mean, web-us-chicago-1 or web-us-ashburn-1-bbbb1"},
		{"nosuch", "", "Oracle Cloud lists no cluster named nosuch: kcx cloud oci shows what it lists, and an id works too"},
	} {
		e, l := cloudFixture(t)
		r := f.kcx(e, l, noTerminal, "oci", c.name)
		if c.err != "" {
			if r.err != c.err {
				t.Errorf("%s: %+v", c.name, r)
			}
			continue
		}
		if r.err != "" || !strings.HasPrefix(r.out, "kcx: added "+c.added+" to ") {
			t.Errorf("%s: %+v", c.name, r)
		}
	}
}

// A name that one cluster has in kcx, and another in the cloud, is the first's;
// and names and ids go together.
func TestCloudByNameAndID(t *testing.T) {
	e, l := cloudFixture(t)
	mine := filepath.Join(l.Profiles, "mine.toml")
	writeTestFile(t, mine, "[provider.p]\nkind = \"oke\"\n[group.g]\nprovider = \"p\"\n[cluster.prod]\ngroup = \"g\"\nid = \""+chicago+"1\"\n")
	f := &fakeCloud{clusters: []fakeCluster{{id: chicago + "1", name: "x"}, {id: chicago + "2", name: "prod"}, {id: chicago + "3", name: "api"}}}
	r := f.kcx(e, l, noTerminal, "oci", "prod", "api", ashburn+"404")
	if r.err != "1 cluster not added" || !strings.Contains(r.errs, "kcx: in kcx already: prod ("+mine+")\n") || !strings.Contains(r.errs, "kcx: "+ashburn+"404: oci: Not found") || !strings.HasPrefix(r.out, "kcx: added api to ") {
		t.Errorf("%+v", r)
	}
	// cloud.toml stands on its own: a provider of the user's file is not used,
	// though it is the same account.
	if set := loadProfiles(t, l.Profiles); set.ProviderOf(set.Clusters["api"]).Name != "oci" || len(set.Providers) != 2 {
		t.Errorf("%+v", set.ProviderOf(set.Clusters["api"]))
	}
}

// By id: no list is asked for, so it works where a search is not allowed.
func TestCloudByID(t *testing.T) {
	e, l := cloudFixture(t)
	f := &fakeCloud{clusters: []fakeCluster{{id: chicago + "1", name: "web"}, {id: ashburn + "1", name: "web"}}}
	r := f.kcx(e, l, noTerminal, "oci", chicago+"1", chicago+"1")
	if r.err != "" || !strings.HasPrefix(r.out, "kcx: added web to ") || r.errs != "" {
		t.Fatalf("%+v", r)
	}
	if len(f.calls) != 1 || !strings.HasPrefix(f.calls[0], "oci ce cluster get --cluster-id "+chicago+"1 --region us-chicago-1 ") {
		t.Fatalf("asked: %q", f.calls)
	}
	r = f.kcx(e, l, noTerminal, "oci", ashburn+"1", ashburn+"404", chicago+"1")
	if r.err != "1 cluster not added" || !strings.HasPrefix(r.out, "kcx: added web-us-ashburn-1 to ") ||
		!strings.Contains(r.errs, "kcx: "+ashburn+"404: oci: Not found (404 NotAuthorizedOrNotFound)\n") || !strings.Contains(r.errs, "kcx: in kcx already: web (") {
		t.Errorf("%+v", r)
	}
	if set := loadProfiles(t, l.Profiles); set.Clusters["web"].ID != chicago+"1" || set.Clusters["web-us-ashburn-1"].ID != ashburn+"1" {
		t.Errorf("%v", set.Names())
	}
}

// --dry-run prints, on standard output and with nothing else there, the bytes
// that the same command without it writes.
func TestCloudDryRun(t *testing.T) {
	e, l := cloudFixture(t)
	f := &fakeCloud{clusters: []fakeCluster{{id: chicago + "1", name: "a"}, {id: ashburn + "1", name: "b"}}}
	path := filepath.Join(l.Profiles, "cloud.toml")
	lock := filepath.Join(l.Temp, ".cloud.lock")
	before := ""
	for i, name := range []string{"a", "b"} {
		dry := f.kcx(e, l, noTerminal, "oci", name, "--dry-run")
		if _, err := os.Stat(lock); i == 0 && err == nil {
			t.Error("a dry run left " + lock)
		}
		if now, _ := os.ReadFile(path); dry.err != "" || string(now) != before || !strings.HasSuffix(dry.errs, "kcx: a dry run: nothing was written; this would go to the end of "+path+"\n") {
			t.Fatalf("%+v; the file: %q", dry, now)
		}
		if r := f.kcx(e, l, noTerminal, "oci", name); r.err != "" {
			t.Fatalf("%+v", r)
		}
		after := readTestFile(t, path)
		if _, err := os.Stat(lock); err != nil {
			t.Error(err)
		}
		if after != before+dry.out {
			t.Fatalf("the dry run printed\n%s\nand the file is\n%s", dry.out, after)
		}
		before = after
	}
	if r := f.kcx(e, l, noTerminal, "oci", "a", "--dry-run"); r.err != "" || r.out != "" {
		t.Errorf("nothing to add: %+v", r)
	}
}

// Names: what kcx cannot take, and what something else has, never reaches the
// file as it is, and the result always loads.
func TestCloudNames(t *testing.T) {
	e, l := cloudFixture(t) // alpha and beta are cluster files
	writeTestFile(t, filepath.Join(l.Profiles, "acme.toml"), `
[provider.p]
command = ["p", "{out}"]
[group.g]
provider = "p"
[cluster.Taken]
group   = "g"
aliases = ["nick"]
`)
	writeKubeconfig(t, l.State, "stray", "stray", "stray", "https://stray.example.test:6443", "")
	writeKubeconfig(t, l.PermFile("other"), "kind-dev", "kind-dev", "kind-dev", "https://dev.example.test:6443", "")
	writeKubeconfig(t, l.TempFile("t1", "lab"), "k3d-x", "k3d-x", "k3d-x", "https://t1.example.test:6443", "")
	long := strings.Repeat("long-", 14) + "name"
	names := []struct{ cloud, kcx string }{
		{"alpha", "alpha-us-chicago-1-aaaa10"}, // a cluster file, and ALPHA beside it in the list
		{"ALPHA", "ALPHA-us-chicago-1-aaaa11"},
		{"taken", "taken-us-chicago-1"}, // a profile cluster, in another case
		{"nick", "nick-us-chicago-1"},   // an alias
		{"stray", "stray-us-chicago-1"}, // another tool's context
		{"t1", "t1-us-chicago-1"},       // a temp cluster's file
		{"dev", "dev-us-chicago-1"},     // kind-dev by its short name
		{"kind-dev", "kind-dev-us-chicago-1"},
		{"BETA", "BETA-us-chicago-1"}, // a cluster file in another case
		{"run", "run-us-chicago-1"},   // a command of kcx's
		{"a.b.c", "a.b.c"},            // a dot, which TOML would split at
		{"My \"cluster\"\n[provider.x]", "My-cluster-provider.x"},
		{"r\u00e9seau", "r-seau"},
		{"---", "cluster-us-chicago-1-aaaa23"}, // two without a name of use are the same name twice
		{"", "cluster-us-chicago-1-aaaa24"},
		{long, "long-long-long-long-long-long-long-long-lon-us-chicago-1-aaaa25"}, // as are two that are cut
		{long + "2", "long-long-long-long-long-long-long-long-lon-us-chicago-1-aaaa26"},
	}
	f := &fakeCloud{}
	for i, n := range names {
		f.clusters = append(f.clusters, fakeCluster{id: chicago + strconv.Itoa(10+i), name: n.cloud})
	}
	r := f.kcx(e, l, noTerminal, "oci", "--all")
	if r.err != "" {
		t.Fatalf("%+v", r)
	}
	set := loadProfiles(t, l.Profiles)
	got := map[string]string{}
	for n, c := range set.Clusters {
		if !layout.ValidName(n) {
			t.Errorf("%q is no name", n)
		}
		got[c.ID] = n
	}
	for i, n := range names {
		if name := got[chicago+strconv.Itoa(10+i)]; name != n.kcx {
			t.Errorf("%q is %q, want %q", n.cloud, name, n.kcx)
		}
	}
	if len(set.Clusters) != len(names)+1 || len(set.Providers) != 2 || len(set.Groups) != 2 {
		t.Errorf("%d clusters, %d providers, %d groups", len(set.Clusters), len(set.Providers), len(set.Groups))
	}
	text := readTestFile(t, filepath.Join(l.Profiles, "cloud.toml"))
	for _, want := range []string{"\n[cluster.\"a.b.c\"]\n", "\n# \"My \\\"cluster\\\"\\U0000000A[provider.x]\" in Oracle Cloud\n[cluster.\"My-cluster-provider.x\"]\n"} {
		if !strings.Contains(text, want) {
			t.Errorf("no %q in\n%s", want, text)
		}
	}
	// Listed again, each keeps its name.
	again := f.kcx(e, l, noTerminal, "oci")
	for _, n := range names {
		if !strings.Contains(again.out, "\n"+n.kcx+" ") {
			t.Errorf("%s is not listed under its name:\n%s", n.kcx, again.out)
		}
	}
}

// A second cluster of a name gets the same name whether or not the first is in
// kcx by then.
func TestCloudNamesHoldStill(t *testing.T) {
	e, l := cloudFixture(t)
	f := &fakeCloud{clusters: []fakeCluster{{id: chicago + "1", name: "web"}, {id: ashburn + "1", name: "web"}}}
	first := f.kcx(e, l, noTerminal, "oci").out
	if r := f.kcx(e, l, noTerminal, "oci", "web-us-chicago-1"); r.err != "" {
		t.Fatalf("%+v", r)
	}
	second := f.kcx(e, l, noTerminal, "oci").out
	if want := strings.Replace(first, "active  -  ", "active  yes", 1); second != want || !strings.Contains(first, "web-us-ashburn-1") {
		t.Errorf("first\n%s\nthen\n%s", first, second)
	}
}

// oracleKube writes the kube file oci makes for a cluster: a context of Oracle's
// naming, and a user who gets a token for the id.
func oracleKube(t *testing.T, path, id string) {
	t.Helper()
	writeTestFile(t, path, `apiVersion: v1
kind: Config
clusters: [{name: cluster-x, cluster: {server: "https://192.0.2.1:6443"}}]
contexts: [{name: context-x, context: {cluster: cluster-x, user: user-x}}]
users:
- name: user-x
  user:
    exec: {apiVersion: client.authentication.k8s.io/v1beta1, command: oci, interactiveMode: Never, args: [ce, cluster, generate-token, --cluster-id, `+id+`, --region, us-chicago-1]}
`)
}

// The clusters kcx has from before it knew the cloud: by the id a command
// provider takes as its host, by the kube file of a profile cluster, and by a
// file without a profile, whose name the new entry takes.
func TestCloudKnowsWhatKcxHas(t *testing.T) {
	e, l := cloudFixture(t)
	mine := filepath.Join(l.Profiles, "mine.toml")
	writeTestFile(t, mine, `
[provider.oke-chicago]
command = ["oci", "ce", "cluster", "create-kubeconfig", "--cluster-id", "{host}", "--file", "{out}"]
[group.oci]
label    = "Mine"
provider = "oke-chicago"
[cluster.pasted]
group = "oci"
host  = "`+chicago+`1"
[cluster.byfile]
group   = "oci"
aliases = ["bf"]
[cluster.stale]
group = "oci"
id    = "`+chicago+`3"
`)
	oracleKube(t, l.PermFile("byfile"), chicago+"2")
	oracleKube(t, l.PermFile("stale"), chicago+"9") // the profile's id counts, not an old file's
	oracleKube(t, l.PermFile("added-by-hand"), chicago+"4")
	oracleKube(t, l.PermFile("odd name"), chicago+"5") // not a name kcx takes
	oracleKube(t, l.PermFile("two"), chicago+"6")
	two := strings.Replace(readTestFile(t, l.PermFile("two")), "contexts: [", "contexts: [{name: more, context: {cluster: cluster-x, user: user-x}}, ", 1)
	writeTestFile(t, l.PermFile("two"), two) // not one cluster's file
	f := &fakeCloud{clusters: []fakeCluster{{id: chicago + "1", name: "one"}, {id: chicago + "2", name: "two"}, {id: chicago + "3", name: "three"}, {id: chicago + "4", name: "four"}, {id: chicago + "5", name: "five"}, {id: chicago + "6", name: "six"}, {id: chicago + "9", name: "nine"}}}
	r := f.kcx(e, l, "a\n", "oci")
	if want := "  1) five           us-chicago-1  active\n  2) added-by-hand  us-chicago-1  active  four in Oracle Cloud\n  3) nine           us-chicago-1  active\n  4) pasted         us-chicago-1  active  in kcx already, one in Oracle Cloud\n" +
		"  5) six            us-chicago-1  active\n  6) stale          us-chicago-1  active  in kcx already, three in Oracle Cloud\n  7) byfile         us-chicago-1  active  in kcx already, two in Oracle Cloud\n"; !strings.Contains(r.shown, want) {
		t.Errorf("the menu shows\n%s\nwant\n%s", r.shown, want)
	}
	if r.err != "" || !strings.HasPrefix(r.out, "kcx: added five, added-by-hand, nine, six to ") || !strings.Contains(r.errs, "kcx: in kcx already: pasted, stale, byfile ("+mine+")\n") {
		t.Errorf("%+v", r)
	}
	// The user's own oci group stays, and kcx's gets the next name.
	set := loadProfiles(t, l.Profiles)
	c := set.Clusters["added-by-hand"]
	if c.ID != chicago+"4" || c.Group != "oci-2" || set.ProviderOf(c).Name != "oci-2" || set.Groups["oci"].Source != mine {
		t.Errorf("%+v", c)
	}
	if r := f.kcx(e, l, noTerminal); r.err != "" || r.out != "CLOUD  NAME                TOOL            CLUSTERS\naws    AWS (EKS)           aws (found)     0\nazure  Azure (AKS)         az (found)      0\ngcp    Google Cloud (GKE)  gcloud (found)  0\noci    Oracle Cloud (OKE)  oci (found)     7\n" {
		t.Errorf("kcx cloud: %+v", r)
	}
}

// The account and the way to sign in go into the provider, from the command line
// or from the variables oci itself reads, and each pair gets a provider.
func TestCloudAccounts(t *testing.T) {
	e, l := cloudFixture(t)
	f := &fakeCloud{clusters: []fakeCluster{{id: chicago + "1", name: "a"}, {id: chicago + "2", name: "b"}, {id: chicago + "3", name: "c"}, {id: chicago + "4", name: "d"}}}
	for _, args := range [][]string{{"a"}, {"b", "--account", "work", "--auth=security_token"}, {"--account=work", "c"}} {
		if r := f.kcx(e, l, noTerminal, append([]string{"oci"}, args...)...); r.err != "" {
			t.Fatalf("%v: %+v", args, r)
		}
	}
	e["OCI_CLI_PROFILE"], e["OCI_CLI_AUTH"] = "work", "security_token"
	f.calls = nil
	if r := f.kcx(e, l, noTerminal, "oci", "d"); r.err != "" {
		t.Fatalf("%+v", r)
	}
	for _, call := range f.calls {
		if !strings.Contains(call, " --auth security_token --profile work ") {
			t.Errorf("asked as someone else: %s", call)
		}
	}
	set := loadProfiles(t, l.Profiles)
	for name, want := range map[string]string{"a": "oci||", "b": "oci-work|work|security_token", "c": "oci-work-2|work|", "d": "oci-work|work|security_token"} {
		c := set.Clusters[name]
		p := set.ProviderOf(c)
		if got := p.Name + "|" + p.Account + "|" + p.Auth; got != want || c.Group != p.Name {
			t.Errorf("%s: %s in group %s, want %s", name, got, c.Group, want)
		}
	}
	if g := set.Groups["oci-work"]; g.Label != "Oracle Cloud (OKE), work" || len(set.Providers) != 3 {
		t.Errorf("%+v", g)
	}
	delete(e, "OCI_CLI_AUTH")
	e["OCI_CLI_PROFILE"] = `ACME\user "x"`
	f.clusters = append(f.clusters, fakeCluster{id: chicago + "5", name: "e"}, fakeCluster{id: chicago + "6", name: "f"})
	if r := f.kcx(e, l, noTerminal, "oci", "e"); r.err != "" {
		t.Fatalf("%+v", r)
	}
	if set := loadProfiles(t, l.Profiles); set.ProviderOf(set.Clusters["e"]).Account != `ACME\user "x"` || set.Clusters["e"].Group != "oci-ACME-user-x" {
		t.Errorf("%+v", set.ProviderOf(set.Clusters["e"]))
	}
	// Bytes that are no text cannot be kept in TOML, so nothing is written.
	path := filepath.Join(l.Profiles, "cloud.toml")
	before := readTestFile(t, path)
	e["OCI_CLI_PROFILE"] = "caf\xe9"
	if r := f.kcx(e, l, noTerminal, "oci", "f"); r.err != "nothing was written: f would not read back as "+chicago+"6" || readTestFile(t, path) != before {
		t.Errorf("%+v", r)
	}
	e["OCI_CLI_PROFILE"] = "--config-file=x"
	if r := f.kcx(e, l, noTerminal, "oci"); r.err != `usage: account "--config-file=x" is not an account's name` {
		t.Errorf("%+v", r)
	}
}

// A region that fails hides none of the others, and makes the command fail once
// the work is done. Only a full list tells which clusters are gone.
func TestCloudRegionsThatFail(t *testing.T) {
	e, l := cloudFixture(t)
	f := &fakeCloud{clusters: []fakeCluster{{id: chicago + "1", name: "a"}, {id: ashburn + "1", name: "b"}}}
	if r := f.kcx(e, l, noTerminal, "oci", "--all"); r.err != "" {
		t.Fatalf("%+v", r)
	}
	f.clusters = []fakeCluster{{id: chicago + "2", name: "c"}}
	f.regions = []string{"us-chicago-1", "us-ashburn-1"}
	f.fails = map[string]string{"us-ashburn-1": "RequestException:\n{\n  \"message\": \"The request timed out. The request may have reached the service.\"\n}\n"}
	r := f.kcx(e, l, noTerminal, "oci", "--all")
	if r.err != "the list may be short: 1 region gave no full answer; to add a cluster that is not in it: kcx cloud oci ID" || !strings.HasPrefix(r.out, "kcx: added c to ") || !strings.Contains(r.errs, "kcx: us-ashburn-1: oci: The request timed out\n") || strings.Contains(r.errs, "does not list") {
		t.Errorf("%+v", r)
	}
	if r := f.kcx(e, l, noTerminal, "oci", "--region", "us-chicago-1"); r.err != "" || !strings.Contains(r.errs, "does not list a: ") || strings.Contains(r.errs, "does not list b") {
		t.Errorf("one region says nothing of the others: %+v", r)
	}
	f.fails = nil
	path := filepath.Join(l.Profiles, "cloud.toml")
	before := readTestFile(t, path)
	if r := f.kcx(e, l, noTerminal, "oci"); r.err != "" || !strings.Contains(r.errs, "kcx: Oracle Cloud does not list a: if it is gone, take it out of "+path+"\nkcx: Oracle Cloud does not list b: ") || strings.Contains(r.errs, "not list c") {
		t.Errorf("%+v", r)
	}
	// The default account may be another by now, and use other regions.
	f.regions = []string{"us-chicago-1"}
	if r := f.kcx(e, l, noTerminal, "oci"); r.err != "" || !strings.Contains(r.errs, "does not list a: ") || strings.Contains(r.errs, "does not list b") {
		t.Errorf("a list says nothing of a region it did not go through: %+v", r)
	}
	f.regions = []string{"us-chicago-1", "us-ashburn-1"}
	if r := f.kcx(e, l, noTerminal, "oci", "--account", "other"); strings.Contains(r.errs, "does not list") {
		t.Errorf("another account's list says nothing of this one's: %+v", r)
	}
	if readTestFile(t, path) != before {
		t.Error("kcx takes nothing out")
	}
	f.fails = map[string]string{"regions": "ServiceError:\n{\"code\": \"NotAuthenticated\", \"message\": \"No.\", \"status\": 401}\n"}
	if r := f.kcx(e, l, noTerminal, "oci"); !strings.HasPrefix(r.err, "oci: No (401 NotAuthenticated); sign in with oci setup config") {
		t.Errorf("%+v", r)
	}
	f.fails = map[string]string{"us-chicago-1": "ERROR: broken\n", "us-ashburn-1": "ERROR: broken\n"}
	if r := f.kcx(e, l, noTerminal, "oci"); !strings.HasPrefix(r.err, "the list may be short: 2 regions gave no full answer; ") || strings.Contains(r.errs, "lists no cluster") {
		t.Errorf("no answer is not an empty list: %+v", r)
	}
}

// What cannot work is refused before the cloud is asked anything.
func TestCloudRefusesFirst(t *testing.T) {
	f := &fakeCloud{clusters: []fakeCluster{{id: chicago + "1", name: "a"}}}
	for name, c := range map[string]struct {
		args  []string
		setup func(e env, l layout.Layout)
		err   string
	}{
		"another cloud":       {args: []string{"nosuch"}, err: "usage: kcx cloud knows aws (AWS), azure (Azure), gcp (Google Cloud), oci (Oracle Cloud), not nosuch"},
		"no cloud":            {args: []string{"--all"}, err: "usage: name the cloud first: kcx cloud ["},
		"an option":           {args: []string{"oci", "--force"}, err: "usage: unknown option --force: kcx cloud ["},
		"an option's value":   {args: []string{"oci", "--region"}, err: "usage: --region needs a value"},
		"an empty value":      {args: []string{"oci", "--account="}, err: "usage: --account needs a value"},
		"two regions in one":  {args: []string{"oci", "--region=a,b"}, err: "usage: --region takes one region, such as us-ashburn-1, and can be given again; not a,b"},
		"an account":          {args: []string{"oci", "--account", "--debug"}, err: `usage: account "--debug" is not an account's name`},
		"a way to sign in":    {args: []string{"oci", "--auth", "a b"}, err: `usage: auth "a b" is not a word such as security_token`},
		"names and all":       {args: []string{"oci", "a", "--all"}, err: "usage: --all adds every cluster: give it, or name the clusters"},
		"another thing's id":  {args: []string{"oci", "ocid1.compartment.oc1..aaaa"}, err: "usage: ocid1.compartment.oc1..aaaa is not the id of a cluster in Oracle Cloud (ocid1.cluster.REALM.REGION.UNIQUE)"},
		"half an id":          {args: []string{"oci", "ocid1.cluster.oc1.iad"}, err: "usage: ocid1.cluster.oc1.iad is not the id of a cluster in Oracle Cloud"},
		"a lab node":          {args: []string{"oci", "a"}, setup: func(e env, _ layout.Layout) { e["KCX_LAB_NODE"] = "1" }, err: "this machine is a lab node"},
		"no directory":        {args: []string{"oci", "a"}, setup: func(e env, l layout.Layout) { e["KCX_PROFILES"] = l.Config }, err: "KCX_PROFILES names no directory, and kcx cloud writes to no file but its own, cloud.toml"},
		"no oci":              {args: []string{"oci"}, setup: func(env, layout.Layout) { lookPath = func(string) (string, error) { return "", os.ErrNotExist } }, err: "oci is not on PATH: install Oracle Cloud's command line"},
		"a read-only shell":   {args: []string{"oci"}, setup: func(e env, _ layout.Layout) { e[EnvRO] = "x (READ-ONLY)" }, err: "this is a READ-ONLY shell"},
		"profiles that break": {args: []string{"oci"}, setup: func(_ env, l layout.Layout) { writeTestFile(t, filepath.Join(l.Profiles, "x.toml"), "[") }, err: filepath.Join("kcx", "profiles", "x.toml")},
	} {
		e, l := cloudFixture(t)
		if c.setup != nil {
			c.setup(e, l)
		}
		f.calls = nil
		r := f.kcx(e, l, noTerminal, c.args...)
		if !strings.Contains(r.err, c.err) || strings.HasPrefix(c.err, "usage: ") != strings.HasPrefix(r.err, "usage: ") || len(f.calls) != 0 {
			t.Errorf("%s: %+v, asked %q; want %s", name, r, f.calls, c.err)
		}
		if _, err := os.Stat(filepath.Join(l.Profiles, "cloud.toml")); err == nil {
			t.Errorf("%s: a file was written", name)
		}
	}
	// A list alone is fine on a lab node.
	e, l := cloudFixture(t)
	e["KCX_LAB_NODE"] = "1"
	if r := f.kcx(e, l, noTerminal, "oci"); r.err != "" || !strings.Contains(r.out, chicago+"1") {
		t.Errorf("%+v", r)
	}
	if r := f.kcx(e, l, noTerminal, "oci", "a", "--dry-run"); r.err != "" || !strings.Contains(r.out, "[cluster.a]") {
		t.Errorf("%+v", r)
	}
}

// The user's own text in cloud.toml stays as it is, wherever the file really is
// and whatever its mode; where KCX_PROFILES lists several places, one is chosen.
func TestCloudFileIsKept(t *testing.T) {
	f := &fakeCloud{clusters: []fakeCluster{{id: chicago + "1", name: "a"}}}
	e, l := cloudFixture(t)
	const mine = "# my notes\n[provider.mine]\nkind = \"oke\"\n\n[group.clouds] # renamed\nprovider = \"mine\"\nlabel = \"Clouds\" # no newline at the end"
	real := filepath.Join(t.TempDir(), "dotfiles", "clouds.toml")
	writeTestFile(t, real, mine)
	path := filepath.Join(l.Profiles, "cloud.toml")
	if err := os.MkdirAll(l.Profiles, 0o700); err != nil {
		t.Fatal(err)
	}
	link := os.Symlink(real, path)
	if link != nil {
		path = real // a Windows without the right to make links
		e["KCX_PROFILES"] = filepath.Dir(real)
		if err := os.Rename(real, filepath.Join(filepath.Dir(real), "cloud.toml")); err != nil {
			t.Fatal(err)
		}
		path = filepath.Join(filepath.Dir(real), "cloud.toml")
	}
	if err := os.Chmod(path, 0o640); err != nil {
		t.Fatal(err)
	}
	if r := f.kcx(e, l, noTerminal, "oci", "a"); r.err != "" {
		t.Fatalf("%+v", r)
	}
	if got, want := readTestFile(t, path), mine+"\n\n[cluster.a]\ngroup = \"clouds\"\nsite  = \"us-chicago-1\"\nid    = \""+chicago+"1\"\n"; got != want {
		t.Errorf("the file:\n%s\nwant\n%s", got, want)
	}
	if link == nil {
		if info, err := os.Lstat(path); err != nil || info.Mode()&os.ModeSymlink == 0 {
			t.Errorf("the link is gone: %v, %v", info, err)
		}
		if info, err := os.Stat(real); err != nil || runtime.GOOS != "windows" && info.Mode().Perm() != 0o640 {
			t.Errorf("the mode changed: %v, %v", info, err)
		}
	}

	for _, c := range []struct {
		sources []string
		want    string
	}{
		{[]string{"acme.toml", "", "second", "third"}, "second/cloud.toml"},
		{[]string{"new", "second"}, "new/cloud.toml"}, // made when it is needed
		{[]string{"gone.toml", "second"}, "second/cloud.toml"},
		{[]string{"second", "cloud.toml"}, "cloud.toml"},
	} {
		dir := t.TempDir()
		writeTestFile(t, filepath.Join(dir, "acme.toml"), "")
		writeTestFile(t, filepath.Join(dir, "second", "x.toml"), "")
		for i, s := range c.sources {
			if s != "" {
				c.sources[i] = filepath.Join(dir, s)
			}
		}
		want := filepath.Join(dir, filepath.FromSlash(c.want))
		e["KCX_PROFILES"] = strings.Join(c.sources, string(os.PathListSeparator))
		if r := f.kcx(e, l, noTerminal, "oci", "a"); r.err != "" || !strings.Contains(r.out, " to "+want+"\n") {
			t.Errorf("%v: %+v", c.sources, r)
		}
		if set := loadProfiles(t, c.sources...); set.Clusters["a"] == nil || set.Clusters["a"].Source != want {
			t.Errorf("%v: %v", c.sources, set.Clusters["a"])
		}
	}
}

// What another program adds while the cloud answers counts, and a group of
// another file that uses kcx's provider is not kcx's.
func TestCloudMeantime(t *testing.T) {
	e, l := cloudFixture(t)
	f := &fakeCloud{clusters: []fakeCluster{{id: chicago + "1", name: "a"}, {id: chicago + "2", name: "b"}, {id: chicago + "3", name: "c"}}}
	if r := f.kcx(e, l, noTerminal, "oci", "a"); r.err != "" {
		t.Fatalf("%+v", r)
	}
	other := filepath.Join(l.Profiles, "another.toml") // read before cloud.toml
	f.meantime = func() {
		writeTestFile(t, other, "[group.first]\nprovider = \"oci\"\n[cluster.b]\ngroup = \"first\"\nid = \""+chicago+"2\"\n")
	}
	if r := f.kcx(e, l, noTerminal, "oci", "b", "c"); r.err != "" || !strings.Contains(r.errs, "kcx: in kcx already: b ("+other+")\n") || !strings.HasPrefix(r.out, "kcx: added c to ") {
		t.Errorf("%+v", r)
	}
	if set := loadProfiles(t, l.Profiles); set.Clusters["c"].Group != "oci" {
		t.Errorf("%+v", set.Clusters["c"])
	}

	// So does what is added while the cloud describes the chosen ones, after that.
	f.clusters = append(f.clusters, fakeCluster{id: chicago + "4", name: "d"}, fakeCluster{id: chicago + "5", name: "e"})
	last := filepath.Join(l.Profiles, "last.toml")
	f.meantime = func() {
		if strings.Contains(f.calls[len(f.calls)-1], " ce cluster get ") {
			writeTestFile(t, last, "[group.last]\nprovider = \"oci\"\n[cluster.d]\ngroup = \"last\"\nid = \""+chicago+"4\"\n[cluster.e]\ngroup = \"last\"\nid = \""+chicago+"9\"\n")
		}
	}
	if r := f.kcx(e, l, noTerminal, "oci", "d", "e"); r.err != "" || !strings.Contains(r.errs, "kcx: in kcx already: d ("+last+")\n") || !strings.HasPrefix(r.out, "kcx: added e-us-chicago-1 to ") {
		t.Errorf("%+v", r)
	}
	if set := loadProfiles(t, l.Profiles); set.Clusters["e-us-chicago-1"].ID != chicago+"5" || set.Clusters["d"].Group != "last" {
		t.Errorf("%+v", set.Clusters)
	}
}

// Several at once, as a script may start them, lose nothing of each other's, and
// clusters of one name do not get in each other's way.
func TestCloudSeveralAtOnce(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("a file that is being replaced is shut to a reader for a moment there: a run may fail, and loses nothing")
	}
	e, l := cloudFixture(t)
	f := &fakeCloud{}
	const n = 12
	for i := range n {
		f.clusters = append(f.clusters, fakeCluster{id: fmt.Sprintf("%s%02d", chicago, i), name: "web"})
	}
	results := make([]result, n)
	var wg sync.WaitGroup
	for i := range n {
		wg.Go(func() { results[i] = f.kcx(e, l, noTerminal, "oci", f.clusters[i].id) })
	}
	wg.Wait()
	for i, r := range results {
		if r.err != "" || !strings.HasPrefix(r.out, "kcx: added web") {
			t.Errorf("%d: %+v", i, r)
		}
	}
	if set := loadProfiles(t, l.Profiles); len(set.Clusters) != n {
		t.Errorf("%d of %d clusters are in the file: %v", len(set.Clusters), n, set.Names())
	}
}

// Ctrl-C while the cloud answers ends the tool's calls and kcx, with a shell's
// status for it and no message.
func TestCloudInterrupted(t *testing.T) {
	needsPOSIX(t) // on Windows a program cannot send itself a Ctrl-C
	if signal.Ignored(os.Interrupt) {
		t.Skip("Ctrl-C is ignored here, as in a script's background job")
	}
	e, l := cloudFixture(t)
	f := &fakeCloud{clusters: []fakeCluster{{id: chicago + "1", name: "a"}}}
	for _, during := range []string{"iam", "search", "ce"} {
		var once sync.Once // the regions are asked side by side
		var waiting atomic.Int32
		run := func(ctx context.Context, args []string) ([]byte, []byte, error) {
			if args[1] != during {
				return f.run(ctx, args)
			}
			waiting.Add(1)
			once.Do(func() {
				if self, err := os.FindProcess(os.Getpid()); err != nil || self.Signal(os.Interrupt) != nil {
					t.Error("no interrupt")
				}
			})
			select {
			case <-ctx.Done():
				waiting.Add(-1)
			case <-time.After(10 * time.Second):
			}
			return nil, nil, errors.New("signal: killed")
		}
		var out, errb bytes.Buffer
		a := &App{stdin: strings.NewReader(""), stdout: &out, stderr: &errb, getenv: e.get, lay: l, cloudRun: run}
		err := a.run([]string{"cloud", "oci", "a"})
		if ee := (exitError{}); waiting.Load() != 0 || !errors.As(err, &ee) || ee.code != 130 || out.Len() != 0 || errb.String() != "kcx: asking Oracle Cloud for its clusters\n" {
			t.Errorf("during %s: %d calls not ended, %v, %q, %q", during, waiting.Load(), err, out.String(), errb.String())
		}
	}
	// So it is while kcx asks for the account of gcloud's configuration.
	e["CLOUDSDK_ACTIVE_CONFIG_NAME"] = "work"
	run := func(ctx context.Context, args []string) ([]byte, []byte, error) {
		if self, err := os.FindProcess(os.Getpid()); err != nil || self.Signal(os.Interrupt) != nil {
			t.Error("no interrupt")
		}
		select {
		case <-ctx.Done():
		case <-time.After(10 * time.Second):
			t.Errorf("%q goes on", args)
		}
		return nil, nil, errors.New("signal: killed")
	}
	if r := kcxCloud(run, e, l, noTerminal, "gcp"); r != (result{err: exitError{130}.Error()}) {
		t.Errorf("%+v", r)
	}
	if _, err := os.Stat(l.Profiles); err == nil {
		t.Error("nothing is written")
	}
}

// A result that would stop the profiles from loading is not written, here with
// a name that another profile has got since the names were chosen.
func TestCloudWritesOnlyWhatLoads(t *testing.T) {
	e, l := cloudFixture(t)
	stale := loadProfiles(t, l.Profiles)
	acmeSet(t, l.Profiles)
	a := &App{stdout: io.Discard, stderr: io.Discard, getenv: e.get, lay: l}
	err := a.writeClusters(cloudArgs{cloud: cloud.ByName("oci")}, stale, []cloud.Cluster{{ID: chicago + "1", Name: "prod1", Region: "us-chicago-1", State: "active", Ready: true}}, nil)
	if err == nil || !strings.HasPrefix(err.Error(), "nothing was written, since the profiles would no longer load: cluster prod1 is defined in ") {
		t.Errorf("%v", err)
	}
	if _, err := os.Stat(filepath.Join(l.Profiles, "cloud.toml")); err == nil {
		t.Error("the file is there")
	}
}

// commandWords holds every word run takes as a command that could be a
// cluster's name.
func TestCommandWords(t *testing.T) {
	file, err := parser.ParseFile(token.NewFileSet(), "cli.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	var words []string
	for _, d := range file.Decls {
		fn, ok := d.(*ast.FuncDecl)
		if !ok || fn.Name.Name != "run" {
			continue
		}
		ast.Inspect(fn, func(n ast.Node) bool {
			s, ok := n.(*ast.SwitchStmt)
			if tag, isIdent := (*ast.Ident)(nil), false; ok {
				if tag, isIdent = s.Tag.(*ast.Ident); !isIdent || tag.Name != "cmd" {
					return true
				}
				for _, c := range s.Body.List {
					for _, x := range c.(*ast.CaseClause).List {
						if w, _ := strconv.Unquote(x.(*ast.BasicLit).Value); layout.ValidName(w) && !slices.Contains(words, w) {
							words = append(words, w)
						}
					}
				}
			}
			return true
		})
	}
	slices.Sort(words)
	if !slices.Equal(words, commandWords) {
		t.Errorf("run takes\n%q\ncommandWords has\n%q", words, commandWords)
	}
}

func TestCloudCompletion(t *testing.T) {
	e := env{"HOME": t.TempDir()}
	for _, c := range []struct {
		words []string
		want  string
	}{
		{[]string{"cloud"}, "aws\nazure\ngcp\noci\n"},
		{[]string{"cloud", "gke"}, "--all\n--account\n--project\n--readonly\n--dry-run\n"},
		{[]string{"cloud", "azure"}, "--all\n--subscription\n--readonly\n--dry-run\n"},
		{[]string{"cloud", "aws"}, "--all\n--account\n--region\n--readonly\n--dry-run\n"},
		{[]string{"cloud", "nosuch"}, ""},
		{[]string{"cloud", "oci"}, "--all\n--account\n--auth\n--region\n--readonly\n--dry-run\n"},
		{[]string{"cloud", "oci", "--region"}, ""},
	} {
		if code, out, errs := runKcx(t, e, append([]string{"__complete"}, c.words...)...); code != 0 || out != c.want {
			t.Errorf("%v: %d, %q, %q; want %q", c.words, code, out, errs, c.want)
		}
	}
	if _, out, _ := runKcx(t, e, "__complete"); !strings.Contains(out, "\ncloud\n") {
		t.Errorf("kcx TAB does not offer cloud: %q", out)
	}
}

// The whole way with a program in place of oci: add a cluster by name, switch to
// it, which fetches it, and see that doctor finds the tool.
func TestCloudThenSwitch(t *testing.T) {
	needsPOSIX(t)
	e, l := fixture(t)
	dir := t.TempDir()
	writeTestFile(t, l.Config, "[settings]\nprobe = false\n")
	script := `#!/bin/sh
case "$1 $2" in
  "iam region-subscription") echo '{"data": [{"region-name": "us-chicago-1", "status": "READY"}]}' ;;
  "search resource") echo '{"data": {"items": [{"identifier": "` + chicago + `1", "display-name": "web", "lifecycle-state": "ACTIVE"}]}}' ;;
  "ce cluster")
    case "$3" in
      get) echo '{"data": {"id": "` + chicago + `1", "name": "web", "lifecycle-state": "ACTIVE", "endpoints": {"public-endpoint": "192.0.2.1:6443"}}}' ;;
      create-kubeconfig)
        while [ "$1" != --file ]; do shift; done
        cat > "$2" <<END
apiVersion: v1
kind: Config
clusters: [{name: cluster-x, cluster: {server: "https://192.0.2.1:6443"}}]
contexts: [{name: context-x, context: {cluster: cluster-x, user: user-x}}]
users: [{name: user-x, user: {token: not-a-secret}}]
END
        echo "New config written to the Kubeconfig file $2" ;;
    esac ;;
esac
`
	if err := os.WriteFile(filepath.Join(dir, "oci"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	if code, out, errs := runKcx(t, e, "cloud", "oci", "web"); code != 0 || !strings.Contains(out, "kcx: added web to ") {
		t.Fatalf("%d %q %q", code, out, errs)
	}
	code, out, errs := runKcx(t, e, "web")
	if code != 0 || out != "kcx: fetched web ("+l.PermFile("web")+")\nkcx: switched to web\n" || errs != "kcx: fetching web (Oracle Cloud, us-chicago-1)\n" {
		t.Fatalf("%d %q %q", code, out, errs)
	}
	if _, out, _ := runKcx(t, e, "-c"); out != "web\n" {
		t.Errorf("current: %q", out)
	}
	if _, out, _ := runKcx(t, e, "doctor"); !strings.Contains(out, "provider oci: oci found") {
		t.Errorf("doctor: %q", out)
	}
	if code, out, _ := runKcx(t, e, "profile", "ls"); code != 0 || !strings.Contains(out, "web   oci    us-chicago-1  oci       yes      -") {
		t.Errorf("profile ls: %q", out)
	}
	if code, _, errs := runKcx(t, e, "cloud", "nosuch"); code != 2 || !strings.Contains(errs, "Run kcx -h") {
		t.Errorf("a usage error: %d %q", code, errs)
	}
}
