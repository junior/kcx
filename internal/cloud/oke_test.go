package cloud

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// The files in testdata are what oci 3.99.0 printed in answer to a stand-in for
// Oracle's API: the shapes are the tool's, and every value in them is made up.
func testdata(t *testing.T, name string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// failed is a tool's message in place of an answer.
type failed string

// tool is a stand-in for oci: it answers by the command's words, the region and
// the page, and keeps the commands it was given.
type tool struct {
	t       *testing.T
	answers map[string]any // "search REGION PAGE", "regions" or "get ID": the text printed, or a failed
	mu      sync.Mutex
	calls   [][]string
}

func value(args []string, option string) string {
	if i := slices.Index(args, option); i >= 0 && i+1 < len(args) {
		return args[i+1]
	}
	return ""
}

func (o *tool) run(_ context.Context, args []string) ([]byte, []byte, error) {
	o.mu.Lock()
	o.calls = append(o.calls, args)
	o.mu.Unlock()
	key := strings.Join(args[1:4], " ")
	switch key {
	case "iam region-subscription list":
		key = "regions"
	case "search resource structured-search":
		key = strings.TrimSpace("search " + value(args, "--region") + " " + value(args, "--page"))
	case "ce cluster get":
		key = "get " + value(args, "--cluster-id")
	}
	switch a := o.answers[key].(type) {
	case string:
		return []byte(a), []byte("Warning: a line that means nothing\n"), nil
	case failed:
		return nil, []byte(a), errors.New("exit status 1")
	}
	o.t.Errorf("no answer prepared for %q: %v", key, args)
	return nil, nil, errors.New("exit status 9")
}

// item is a cluster as the search names it.
type item struct {
	ID    string `json:"identifier"`
	Name  string `json:"display-name"`
	State string `json:"lifecycle-state"`
}

func search(next string, items ...item) string {
	out, _ := json.Marshal(map[string]any{"data": map[string]any{"items": items}, "opc-next-page": next})
	return string(out)
}

const chicago, ashburn = "ocid1.cluster.oc1.us-chicago-1.", "ocid1.cluster.oc1.iad."

func TestOKEParse(t *testing.T) {
	for id, want := range map[string]string{
		"ocid1.cluster.oc1.us-chicago-1.aaaamadeup":    "us-chicago-1",
		"ocid1.cluster.oc1.iad.aaaamadeup":             "us-ashburn-1", // the two regions whose ids carry a code
		"ocid1.cluster.oc1.phx.aaaamadeup":             "us-phoenix-1",
		"ocid1.cluster.oc19.eu-madrid-2.aaaamadeup":    "eu-madrid-2",
		"ocid1.cluster.oc1.us-chicago-1.x1.aaaamadeup": "us-chicago-1", // the part Oracle reserves
		"":                                  "",
		"ocid1.cluster.oc1..aaaamadeup":     "", // no region
		"ocid1.nodepool.oc1.iad.aaaamadeup": "",
		"ocid1.cluster.oc1.us-chicago-1.":   "",
		"ocid1.cluster.oc1.us-chicago-1.aaaa --profile x":                     "",
		"ocid1.cluster.oc1.-profile.aaaamadeup":                               "",
		"--file":                                                              "",
		"ocid1.cluster.oc1.us-chicago-1.aaaa\n":                               "",
		"x ocid1.cluster.oc1.us-chicago-1.aaaa":                               "",
		"ocid1.cluster.oc1.us-chicago-1.aaaa$(id)":                            "",
		"ocid1.cluster.oc1.us-chicago-1." + strings.Repeat("a", 255):          "",
		"ocid1.cluster.oc1.us-chicago-1.{env.HOME}":                           "",
		"ocid1.cluster.oc1.us-chicago-1.aaaamadeup;ocid1.cluster.oc1.iad.aaa": "",
	} {
		r, ok := oke.Parse(id)
		if r.region != want || r.Where != want || ok != (want != "") || ok && r.ID != id {
			t.Errorf("Parse(%q) = %+v, %v; want %q", id, r, ok, want)
		}
	}
	if r, _ := oke.Parse(ashburn + "aaaamadeup"); strings.Join(r.Tags, " ") != "us-ashburn-1 us-ashburn-1-madeup" {
		t.Errorf("what tells it from others of its name: %q", r.Tags)
	}
	if r, _ := oke.Parse(ashburn + "ab"); strings.Join(r.Tags, " ") != "us-ashburn-1 us-ashburn-1-ab" {
		t.Errorf("a short one: %q", r.Tags)
	}
}

func TestOKEFetchArgs(t *testing.T) {
	for _, c := range []struct {
		a            Access
		id, endpoint string
		want         string
	}{
		{Access{}, chicago + "aaaa", "",
			"oci ce cluster create-kubeconfig --cluster-id ocid1.cluster.oc1.us-chicago-1.aaaa --region us-chicago-1 --file /tmp/out --token-version 2.0.0 --kube-endpoint PUBLIC_ENDPOINT --with-auth-context --max-retries 3"},
		{Access{Account: "work", Auth: "security_token"}, ashburn + "bbbb", "private",
			"oci ce cluster create-kubeconfig --cluster-id ocid1.cluster.oc1.iad.bbbb --region us-ashburn-1 --file /tmp/out --token-version 2.0.0 --kube-endpoint PRIVATE_ENDPOINT --with-auth-context --auth security_token --profile work --max-retries 3"},
	} {
		if got := strings.Join(oke.FetchArgs(c.a, c.id, c.endpoint, "/tmp/out"), " "); got != c.want {
			t.Errorf("%v %s %q:\n%s\nwant\n%s", c.a, c.id, c.endpoint, got, c.want)
		}
	}
	for _, e := range oke.Endpoints {
		if okeEndpoints[e] == "" {
			t.Errorf("endpoint %s has no word of Oracle's", e)
		}
	}
	if okeEndpoints[oke.Endpoints[0]] != okeEndpoints[""] {
		t.Error("the first endpoint listed is the default")
	}
}

// Every region the account uses is searched, page by page; a region that fails
// is reported beside the clusters of the others; deleted clusters, and one
// named by two regions, do not show twice or at all.
func TestOKEList(t *testing.T) {
	regions := `{"data": [
		{"region-key": "ORD", "region-name": "us-chicago-1", "status": "READY", "is-home-region": true},
		{"region-key": "IAD", "region-name": "us-ashburn-1", "status": "READY"},
		{"region-key": "PHX", "region-name": "us-phoenix-1", "status": "READY"},
		{"region-key": "FRA", "region-name": "eu-frankfurt-1", "status": "IN_PROGRESS"},
		{"region-key": "LHR", "region-name": "uk-london-1", "status": "READY"}]}`
	o := &tool{t: t, answers: map[string]any{
		"regions": regions,
		"search us-chicago-1": search("", item{chicago + "2", "web", "ACTIVE"}, item{chicago + "3", "old", "DELETED"},
			item{chicago + "4", "going", "Deleting"}, item{chicago + "1", "api", "Creating"}),
		"search us-ashburn-1":     search("two", item{ashburn + "1", "p1", "ACTIVE"}),
		"search us-ashburn-1 two": search("", item{ashburn + "0", "p2", "ACTIVE"}, item{chicago + "2", "web", "ACTIVE"}),
		"search us-phoenix-1":     failed(testdata(t, "oke-404.txt")),
		"search uk-london-1":      "", // what oci prints for an empty list
	}}
	l, err := oke.List(context.Background(), o.run, Access{Account: "work", Auth: "security_token"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	want := []Cluster{
		{ID: chicago + "1", Name: "api", Region: "us-chicago-1", State: "creating"},
		{ID: chicago + "2", Name: "web", Region: "us-chicago-1", State: "active"},
		{ID: ashburn + "1", Name: "p1", Region: "us-ashburn-1", State: "active"},
		{ID: ashburn + "0", Name: "p2", Region: "us-ashburn-1", State: "active"},
	}
	if !slices.Equal(l.Clusters, want) {
		t.Errorf("clusters:\n%v\nwant\n%v", l.Clusters, want)
	}
	for id, want := range map[string]bool{chicago + "9": true, ashburn + "9": true, "ocid1.cluster.oc1.phx.9": false, "ocid1.cluster.oc1.eu-frankfurt-1.9": false} {
		if r, _ := oke.Parse(id); l.Covers(r) != want {
			t.Errorf("only a region that answered in full tells of a cluster that is gone: %s, %v", id, !want)
		}
	}
	if got := strings.Join(l.Places, " "); got != "us-chicago-1 us-ashburn-1 us-phoenix-1 uk-london-1" {
		t.Errorf("regions asked: %s", got)
	}
	if len(l.Missed) != 1 || l.Missed[0].Place != "us-phoenix-1" || l.Missed[0].Err.Error() != "oci: Authorization failed or requested resource not found (404 NotAuthorizedOrNotFound)" {
		t.Errorf("missed: %v", l.Missed)
	}
	if len(o.calls) != 6 || !slices.Contains(o.calls[0], "region-subscription") {
		t.Errorf("the regions are asked for first, and alone: %v", o.calls)
	}
	for _, args := range o.calls {
		if value(args, "--auth") != "security_token" || value(args, "--profile") != "work" || value(args, "--max-retries") != "3" || value(args, "--output") != "json" {
			t.Errorf("a command without the account, the bounded retries or the output it needs: %v", args)
		}
		if i := slices.Index(args, "--query"); i < 0 || args[i+1] != "" {
			t.Errorf("a query in the user's own settings of oci would change the answer: %v", args)
		}
	}
}

// The answers as the tool prints them.
func TestOKEListReadsTheToolsOutput(t *testing.T) {
	o := &tool{t: t, answers: map[string]any{
		"regions":                  testdata(t, "oke-regions.json"),
		"search us-chicago-1":      testdata(t, "oke-search.json"),
		"search us-ashburn-1":      testdata(t, "oke-search-page1.json"),
		"search us-ashburn-1 tok2": testdata(t, "oke-search-page2.json"),
	}}
	l, err := oke.List(context.Background(), o.run, Access{}, nil)
	var names []string
	for _, c := range l.Clusters {
		names = append(names, c.Name+" "+c.Region+" "+c.State)
	}
	if got := strings.Join(names, ", "); err != nil || len(l.Missed) != 0 || got != "oke-demo us-chicago-1 active, p1 us-chicago-1 active, p2 us-chicago-1 active" {
		t.Fatalf("%s, %v, %v", got, l.Missed, err)
	}
	for _, args := range o.calls {
		if slices.Contains(args, "--auth") || slices.Contains(args, "--profile") {
			t.Errorf("no account was named: %v", args)
		}
	}
}

// Named regions are all that is asked.
func TestOKEListNamedRegions(t *testing.T) {
	o := &tool{t: t, answers: map[string]any{"search us-chicago-1": search("", item{chicago + "1", "api", "ACTIVE"})}}
	l, err := oke.List(context.Background(), o.run, Access{}, []string{"us-chicago-1"})
	if err != nil || len(l.Clusters) != 1 || len(o.calls) != 1 {
		t.Fatalf("%v %v %v", l, err, o.calls)
	}
}

// A sign-in that does not work stops at the first command, with oci's own words
// and how to sign in.
func TestOKEListWithoutSignIn(t *testing.T) {
	o := &tool{t: t, answers: map[string]any{"regions": failed(testdata(t, "oke-401.txt"))}}
	_, err := oke.List(context.Background(), o.run, Access{}, nil)
	if err == nil || !strings.Contains(err.Error(), "The required information to complete authentication was not provided or was incorrect (401 NotAuthenticated); sign in with oci setup config") {
		t.Fatalf("%v", err)
	}
	if strings.Contains(err.Error(), "--region") {
		t.Errorf("naming a region mends no sign-in: %v", err)
	}
	if len(o.calls) != 1 {
		t.Fatalf("a broken sign-in is tried once, not once per region: %v", o.calls)
	}
	o.answers["regions"] = failed(testdata(t, "oke-404.txt"))
	if _, err := oke.List(context.Background(), o.run, Access{}, nil); err == nil || !strings.HasPrefix(err.Error(), "cannot list the regions this account uses, so name one with --region: oci: Authorization failed") {
		t.Fatalf("no right to list the regions: %v", err)
	}
	// Without a config file a person signs in first; a machine in Oracle's cloud
	// has nothing to sign in, and only the regions are missing.
	o.answers["regions"] = failed(testdata(t, "oke-no-tenancy.txt"))
	if _, err := oke.List(context.Background(), o.run, Access{}, nil); err == nil || err.Error() != "oci: it finds no config file that names a tenancy; "+ociSignIn {
		t.Fatalf("no config file: %v", err)
	}
	if _, err := oke.List(context.Background(), o.run, Access{Auth: "instance_principal"}, nil); err == nil || err.Error() != "cannot list the regions this account uses, so name one with --region: oci: it finds no config file that names a tenancy" {
		t.Fatalf("a machine: %v", err)
	}
	o.answers["regions"] = `{"data": [{"region-name": "us-chicago-1", "status": "IN_PROGRESS"}]}`
	if _, err := oke.List(context.Background(), o.run, Access{}, nil); err == nil || !strings.Contains(err.Error(), "names no region") {
		t.Fatalf("no region ready: %v", err)
	}
}

// What kcx cannot read is said, never shown as an empty list.
func TestOKEListSaysWhatItCannotRead(t *testing.T) {
	endless := &tool{t: t, answers: map[string]any{"search us-chicago-1": search("more", item{chicago + "1", "api", "ACTIVE"}), "search us-chicago-1 more": search("more")}}
	for name, c := range map[string]struct {
		o     *tool
		found int
		want  string
	}{
		"an id of another form": {&tool{t: t, answers: map[string]any{"search us-chicago-1": search("", item{"ocid2.cluster:new", "api", "ACTIVE"}, item{chicago + "1", "web", "ACTIVE"})}}, 1, "an id kcx does not know the form of: ocid2.cluster:new"},
		"another output":        {&tool{t: t, answers: map[string]any{"search us-chicago-1": "+----+\n| id |\n"}}, 0, "kcx cannot read its answer to search resource structured-search"},
		"pages without end":     {endless, 1, "more than 50 pages"},
	} {
		l, err := oke.List(context.Background(), c.o.run, Access{}, []string{"us-chicago-1"})
		if err != nil || len(l.Clusters) != c.found || len(l.Missed) != 1 || !strings.Contains(l.Missed[0].Err.Error(), c.want) {
			t.Errorf("%s: %v, %v", name, l, err)
		}
	}
}

func TestOKEGet(t *testing.T) {
	id := "ocid1.cluster.oc1.us-chicago-1.madeupmadeup"
	get := func(endpoints, config string) string {
		return `{"data": {"id": "` + id + `", "name": "oke-demo", "lifecycle-state": "ACTIVE", "endpoints": ` + endpoints + `, "endpoint-config": ` + config + `}}`
	}
	for name, c := range map[string]struct {
		answer   any
		endpoint string // private is the one that answers only from inside
		err      string
	}{
		"as the tool prints it": {testdata(t, "oke-get.json"), "", ""},
		"no public endpoint":    {get(`{"public-endpoint": null, "private-endpoint": "10.0.0.5:6443"}`, `{"is-public-ip-enabled": false}`), "private", ""},
		"still being created":   {get(`null`, `{"is-public-ip-enabled": true}`), "", ""},
		"public before long":    {get(`{"private-endpoint": "10.0.0.5:6443"}`, `{"is-public-ip-enabled": true}`), "", ""},
		"an old cluster":        {get(`{"kubernetes": "cexample.us-chicago-1.clusters.example:6443"}`, `null`), "legacy", ""},
		"refused":               {failed(testdata(t, "oke-404.txt")), "", "Authorization failed or requested resource not found (404 NotAuthorizedOrNotFound)"},
		"another cluster":       {strings.ReplaceAll(testdata(t, "oke-get.json"), "madeupmadeup", "other"), "", "describes another cluster"},
		"nothing":               {"", "", "describes another cluster, or none"},
	} {
		o := &tool{t: t, answers: map[string]any{"get " + id: c.answer}}
		got, errs := oke.Get(context.Background(), o.run, Access{}, []string{id})
		if c.err != "" {
			if errs[0] == nil || !strings.Contains(errs[0].Error(), c.err) {
				t.Errorf("%s: %v", name, errs[0])
			}
			continue
		}
		if want := (Cluster{ID: id, Name: "oke-demo", Region: "us-chicago-1", State: "active", Endpoint: c.endpoint, Ready: true, Inside: c.endpoint == "private"}); errs[0] != nil || got[0] != want {
			t.Errorf("%s: %v, %v; want %v", name, got[0], errs[0], want)
		}
		if value(o.calls[0], "--region") != "us-chicago-1" {
			t.Errorf("%s: the region is the id's: %v", name, o.calls[0])
		}
	}
	for state, want := range map[string]bool{"UPDATING": true, "CREATING": false, "FAILED": false, "DELETED": false} {
		o := &tool{t: t, answers: map[string]any{"get " + id: strings.Replace(get(`{}`, `{}`), "ACTIVE", state, 1)}}
		if got, errs := oke.Get(context.Background(), o.run, Access{}, []string{id}); errs[0] != nil || got[0].Ready != want {
			t.Errorf("%s: ready %v, %v", state, got[0].Ready, errs[0])
		}
	}
	// What is no id of a cluster never becomes part of a command.
	o := &tool{t: t}
	if _, errs := oke.Get(context.Background(), o.run, Access{}, []string{"--file=x"}); errs[0] == nil || len(o.calls) != 0 {
		t.Errorf("%v, %v", errs, o.calls)
	}
}

func TestOCIMessage(t *testing.T) {
	for _, c := range []struct{ file, want, advice string }{
		{"oke-401.txt", "The required information to complete authentication was not provided or was incorrect (401 NotAuthenticated)", ociSignIn},
		{"oke-404.txt", "Authorization failed or requested resource not found (404 NotAuthorizedOrNotFound)", ""},
		{"oke-network.txt", "The request timed out", ""},
		{"oke-no-config.txt", "Could not find config file at /home/jane/.oci/config", ociSignIn},
		{"oke-no-tenancy.txt", ociNoTenancy, ociSignIn},
		{"oke-no-session.txt", "Config value for 'security_token_file' must be specified when using --auth security_token", ociSignIn},
		{"oke-no-account.txt", "Profile 'nosuch' not found in config file /home/jane/.oci/config", ociSignIn},
		{"oke-passphrase.txt", "it asks for the passphrase of the API key", ociPassphrase},
		{"oke-session-expired.txt", "This CLI session has expired, so it cannot currently be used to run commands", ociSignIn},
		{"oke-bad-auth.txt", "Invalid value for '--auth': 'nosuch' is not one of 'api_key', 'instance_principal', 'security_token', 'instance_obo_user', 'resource_principal', 'oke_workload_identity', 'pkcs11'.", ""},
	} {
		if text, advice := ociMessage([]byte(testdata(t, c.file))); text != c.want || advice != c.advice {
			t.Errorf("%s: %q, %q; want %q, %q", c.file, text, advice, c.want, c.advice)
		}
	}
	for out, want := range map[string]string{
		"":                          "failed (exit status 1)",
		"Warning: something else\n": "failed (exit status 1)",
		"Traceback (most recent call last):\nValueError: { broken\n":            "ValueError: { broken",
		"ERROR: This CLI session has expired, so it cannot currently be used\n": "This CLI session has expired, so it cannot currently be used",
		"ERROR: a \x1b[31mred\x1b[0m line\u202e\n":                              "a [31mred [0m line",
	} {
		if got := oke.Failed([]byte(out), errors.New("exit status 1")).Text; got != want {
			t.Errorf("%q: %q, want %q", out, got, want)
		}
	}
	if n := len(oke.Failed([]byte("ERROR: "+strings.Repeat("long ", 200)), nil).Text); n > 310 {
		t.Errorf("a long message is cut: %d", n)
	}
}

func TestNoAnswerInTime(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Millisecond)
	defer cancel()
	slow := func(ctx context.Context, _ []string) ([]byte, []byte, error) {
		<-ctx.Done()
		return nil, []byte("Warning: whatever\n"), errors.New("signal: killed")
	}
	l, err := oke.List(ctx, slow, Access{}, []string{"us-chicago-1", "us-ashburn-1"})
	if err != nil || len(l.Missed) != 2 || l.Missed[1].Place != "us-ashburn-1" || l.Missed[1].Err.Error() != "oci: no answer within 30s" {
		t.Fatalf("%v, %v", l, err)
	}
}

// A region's name is checked before it becomes part of a command, one from oci's
// own list too.
func TestOKEListChecksRegions(t *testing.T) {
	o := &tool{t: t, answers: map[string]any{"regions": `{"data": [{"region-name": "--debug", "status": "READY"}]}`}}
	l, err := oke.List(context.Background(), o.run, Access{}, nil)
	if err != nil || len(o.calls) != 1 || len(l.Missed) != 1 || l.Missed[0].Err.Error() != "--debug is not the name of a region" {
		t.Fatalf("%v, %v, asked %v", l, err, o.calls)
	}
}
