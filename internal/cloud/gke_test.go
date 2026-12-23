package cloud

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/junior/kcx/v2/internal/kubeconfig"
)

// The gke files in testdata are what gcloud 596.0.1 printed to these commands, in
// answer to a stand-in for Google's API, or wrote: every value is made up.

const (
	web     = "projects/shop-dev/locations/us-central1/clusters/web"
	current = "gcloud config list core/ --format=json"
	jane    = "jane@shop-dev.iam.gserviceaccount.com"
)

// inProject is the command that lists a project's clusters.
func inProject(p string) string {
	return "gcloud container clusters list --project=" + p + " --format=json"
}

func gkeDescribe(name string) string {
	return "gcloud container clusters describe " + name + " --location=us-central1 --project=shop-dev --format=json"
}

func TestGKEParse(t *testing.T) {
	for id, want := range map[string]string{
		web: web,
		"projects/shop-dev/zones/europe-west1-b/clusters/web":                                    "projects/shop-dev/locations/europe-west1-b/clusters/web",
		"https://container.googleapis.com/v1/" + web:                                             web,
		"https://container.googleapis.com/v1beta1/projects/shop-dev/zones/us-east1-b/clusters/w": "projects/shop-dev/locations/us-east1-b/clusters/w",
		"//container.googleapis.com/" + web:                                                      web,
		"gke_shop-dev_us-central1_web":                                                           web,
		"gke_example.com:shop_us-central1_web":                                                   "projects/example.com:shop/locations/us-central1/clusters/web",
		"projects/example.com:shop/locations/us-central1/clusters/web":                           "projects/example.com:shop/locations/us-central1/clusters/web",
		"projects/shop-dev/locations/us-central1/clusters/" + strings.Repeat("n", 63):            "projects/shop-dev/locations/us-central1/clusters/" + strings.Repeat("n", 63),
		"projects/shop-dev/locations/us-central1/clusters/" + strings.Repeat("n", 64):            "",
		"projects/123456789012/locations/us-central1/clusters/web":                               "", // a project's number
		"projects/shop-dev/locations/-/clusters/web":                                             "",
		"projects/shop-dev/locations/us-central1/clusters/Web":                                   "",
		"projects/shop-dev/locations/us-central1/clusters/--impersonate-service-account=x":       "",
		"projects/shop-dev/locations/us-central1/clusters/web/nodePools/p":                       "",
		"projects/shop-dev/locations/us-central1/clusters/web\n":                                 "",
		"projects/shop&calc/locations/us-central1/clusters/web":                                  "",
		"https://example.com/v1/" + web:                                                          "",
		"gke_shop-dev_us-central1_web_x":                                                         "",
		"/" + web:                                                                                "",
		"":                                                                                       "",
		"web":                                                                                    "",
	} {
		r, ok := gke.Parse(id)
		if r.ID != want || ok != (want != "") {
			t.Errorf("Parse(%q) = %q, %v; want %q", id, r.ID, ok, want)
		}
	}
	if r, _ := gke.Parse(web); r.Where != "us-central1" || strings.Join(r.Tags, " ") != "us-central1 shop-dev shop-dev-us-central1" || r.home != "shop-dev" {
		t.Errorf("%+v", r)
	}
}

func TestGKEFetchArgs(t *testing.T) {
	const want = "gcloud container clusters get-credentials web --location=us-central1 --project=shop-dev"
	for _, c := range []struct {
		a              Access
		endpoint, want string
	}{
		{Access{}, "", want},
		{Access{}, "public", want},
		{Access{}, "private", want + " --internal-ip"},
		{Access{Account: jane}, "dns", want + " --account=" + jane + " --dns-endpoint"},
	} {
		if got := strings.Join(gke.FetchArgs(c.a, web, c.endpoint, "/tmp/out"), " "); got != c.want {
			t.Errorf("%s\nwant\n%s", got, c.want)
		}
	}
}

// Without a project named, the one gcloud calls current is asked, and the listing
// says that it is the only one. A cluster on its way out is left out.
func TestGKEList(t *testing.T) {
	o := &lines{t: t, answers: map[string]any{current: testdata(t, "gke-config.json"), inProject("shop-dev"): testdata(t, "gke-list.json")}}
	l, err := gke.List(context.Background(), o.run, Access{}, nil)
	if err != nil || len(l.Missed) != 0 {
		t.Fatal(err, l.Missed)
	}
	at := func(location, name string) string {
		return "projects/shop-dev/locations/" + location + "/clusters/" + name
	}
	if want := []Cluster{{ID: at("us-central1", "dns"), Name: "dns", Region: "us-central1", State: "running"}, {ID: at("us-central1", "inner"), Name: "inner", Region: "us-central1", State: "running"},
		{ID: at("europe-west1-b", "web"), Name: "web", Region: "europe-west1-b", State: "running"}, {ID: web, Name: "web", Region: "us-central1", State: "running"}}; !slices.Equal(l.Clusters, want) {
		t.Errorf("clusters: %+v\nwant %+v", l.Clusters, want)
	}
	if want := []string{"looking in shop-dev alone, gcloud's current project: --project names another"}; !slices.Equal(l.Notes, want) || !slices.Equal(l.Places, []string{"shop-dev"}) {
		t.Errorf("notes %q, places %q", l.Notes, l.Places)
	}
	if r, _ := gke.Parse(at("us-east1", "gone")); !l.Covers(r) {
		t.Error("a cluster of that project that is not listed is not covered")
	}
	if r, _ := gke.Parse("gke_shop-prod_us-central1_web"); l.Covers(r) {
		t.Error("another project's cluster is covered")
	}
}

// Projects that are named, and what can keep one from answering in full: a service
// that is off is an answer, zones that are silent and a refusal are not.
func TestGKEListNamed(t *testing.T) {
	missing := partly{testdata(t, "gke-missing.json"), testdata(t, "gke-missing.txt")}
	with := func(p string) string { return inProject(p) + " --account=" + jane }
	o := &lines{t: t, answers: map[string]any{
		with("shop-prod"): missing, with("no-api"): failed(testdata(t, "gke-off.txt")), with("no-rights"): failed(testdata(t, "gke-denied.txt")), with("empty-one"): testdata(t, "gke-list-none.json"),
	}}
	l, err := gke.List(context.Background(), o.run, Access{Account: jane}, []string{"shop-prod", "no-api", "no-rights", "empty-one"})
	if err != nil {
		t.Fatal(err)
	}
	if want := []Cluster{{ID: strings.Replace(web, "dev", "prod", 1), Name: "web", Region: "us-central1", State: "provisioning"}}; !slices.Equal(l.Clusters, want) {
		t.Errorf("clusters: %+v", l.Clusters)
	}
	var missed []string
	for _, m := range l.Missed {
		missed = append(missed, m.Place+": "+m.Err.Error())
	}
	if want := []string{"shop-prod: gcloud: no answer from us-east1-b, us-east1-c",
		`no-rights: gcloud: Required "container.clusters.list" permission(s) for "projects/no-rights" (403, as ` + jane + ")"}; !slices.Equal(missed, want) {
		t.Errorf("missed %q\nwant %q", missed, want)
	}
	if want := []string{"no-api: its Kubernetes Engine API is not enabled, so it has no clusters"}; !slices.Equal(l.Notes, want) {
		t.Errorf("notes: %q", l.Notes)
	}
	for id, want := range map[string]bool{"gke_no-api_us-central1_x": true, "gke_empty-one_us-central1_x": true, "gke_shop-prod_us-central1_x": false, "gke_no-rights_us-central1_x": false} {
		if r, _ := gke.Parse(id); l.Covers(r) != want {
			t.Errorf("Covers(%s) = %v", id, !want)
		}
	}
}

// Where the service is off in the project asked about, that has no clusters. Google
// may name the project by its number, and it may be another one whose service is
// off: then nobody knows about the clusters.
func TestGKEOff(t *testing.T) {
	const as = " --account=jane@example.com"
	for name, c := range map[string]struct {
		project string // the one Google names
		about   any    // what gcloud says of the one asked about
		none    bool   // it has no clusters
	}{
		"by its id":             {"no-api", nil, true},
		"by its number":         {"123456789012", `{"projectId": "no-api", "projectNumber": "123456789012"}`, true},
		"by a number, bare":     {"123456789012", `{"projectNumber": 123456789012}`, true},
		"another, by its id":    {"shop-dev", `{"projectNumber": "123456789012"}`, false},
		"another, by number":    {"210987654321", `{"projectNumber": "123456789012"}`, false},
		"one kcx may not see":   {"123456789012", failed("ERROR: (gcloud.projects.describe) ResponseError: code=403, message=No.\n"), false},
		"one without a number":  {"123456789012", `{"projectId": "no-api"}`, false},
		"one that begins alike": {"no-api-2", `{"projectNumber": "123456789012"}`, false},
	} {
		answers := map[string]any{inProject("no-api") + as: failed(strings.ReplaceAll(testdata(t, "gke-off.txt"), "no-api", c.project))}
		if c.about != nil {
			answers["gcloud projects describe no-api --format=json"+as] = c.about
		}
		o := &lines{t: t, answers: answers}
		l, err := gke.List(context.Background(), o.run, Access{Account: "jane@example.com"}, []string{"no-api"})
		r, _ := gke.Parse("gke_no-api_us-central1_x")
		if err != nil || l.Covers(r) != c.none || len(l.Notes) == 1 != c.none || len(l.Missed) == 0 != c.none {
			t.Errorf("%s: %+v, %v", name, l, err)
		}
		if want := "gcloud: Kubernetes Engine API has not been used in project " + c.project + " before or it is disabled. Enable it by visiting "; !c.none && !strings.HasPrefix(l.Missed[0].Err.Error(), want) {
			t.Errorf("%s: %v", name, l.Missed[0].Err)
		}
	}
}

func TestGKEListThatFails(t *testing.T) {
	for name, c := range map[string]struct {
		access  Access
		answers map[string]any
		want    string
		missed  int
	}{
		"never set up":         {Access{}, map[string]any{current: testdata(t, "gke-config-none.json")}, "gcloud: it is signed in to no account; sign in with gcloud auth login", 0},
		"no project":           {Access{}, map[string]any{current: testdata(t, "gke-config-account.json")}, "gcloud has no current project: name one with --project", 0},
		"no project, account":  {Access{Account: jane}, map[string]any{current: testdata(t, "gke-config-none.json")}, "gcloud has no current project: name one with --project", 0},
		"a project's number":   {Access{}, map[string]any{current: `{"core": {"project": "123456789012"}}`}, "gcloud's current project is 123456789012, which is not a project's id: name one with --project", 0},
		"no such setup":        {Access{}, map[string]any{current: failed("ERROR: (gcloud.config.list) No such configuration.\n")}, "gcloud: No such configuration", 0},
		"signed out":           {Access{}, map[string]any{current: testdata(t, "gke-config.json"), inProject("shop-dev"): failed(testdata(t, "gke-signed-out.txt"))}, "gcloud: You do not currently have an active account selected; sign in with gcloud auth login", 0},
		"a sign-in that ended": {Access{}, map[string]any{current: testdata(t, "gke-config.json"), inProject("shop-dev"): failed(testdata(t, "gke-expired.txt"))}, "gcloud: Request had invalid authentication credentials. Expected OAuth 2 access token, login cookie or other valid authentication credential. See https://developers.google.com/identity/sign-in/web/devconsole-project (401, as " + jane + "); sign in with gcloud auth login", 0},
		"no list":              {Access{}, map[string]any{current: testdata(t, "gke-config.json"), inProject("shop-dev"): "null"}, "", 1},
		"an odd name":          {Access{}, map[string]any{current: testdata(t, "gke-config.json"), inProject("shop-dev"): `[{"name": "--x", "location": "us-central1", "status": "RUNNING"}]`}, "", 1},
	} {
		o := &lines{t: t, answers: c.answers}
		if l, err := gke.List(context.Background(), o.run, c.access, nil); errText(err) != c.want || len(l.Missed) != c.missed || len(l.Clusters) != 0 {
			t.Errorf("%s: %+v, %v; want %s", name, l, err, c.want)
		}
	}
}

// The account of the configuration that a shell chose, as gcloud says it.
func TestGKEChosen(t *testing.T) {
	for want, c := range map[string]struct {
		answer any
		err    string
	}{
		jane: {testdata(t, "gke-config.json"), ""},
		"":   {testdata(t, "gke-config-none.json"), ""},
	} {
		o := &lines{t: t, answers: map[string]any{current: c.answer}}
		if got, err := gke.Chosen(context.Background(), o.run); got != want || errText(err) != c.err {
			t.Errorf("%q, %v; want %q", got, err, want)
		}
	}
	o := &lines{t: t, answers: map[string]any{current: failed("ERROR: (gcloud.config.list) No such configuration.\n")}}
	if got, err := gke.Chosen(context.Background(), o.run); got != "" || errText(err) != "gcloud: No such configuration" {
		t.Errorf("%q, %v", got, err)
	}
}

func TestGKEGet(t *testing.T) {
	as := func(file, old, new string) string {
		all := testdata(t, file)
		if !strings.Contains(all, old) {
			t.Fatalf("no %s in %s", old, file)
		}
		return strings.ReplaceAll(all, old, new)
	}
	at := func(name string) string { return strings.TrimSuffix(web, "web") + name }
	running := func(name string, f func(c *Cluster)) Cluster {
		c := Cluster{ID: at(name), Name: name, Region: "us-central1", State: "running", Ready: true}
		if f != nil {
			f(&c)
		}
		return c
	}
	const outside = `"dnsEndpointConfig": {
      "allowExternalTraffic": true,`
	for name, c := range map[string]struct {
		cluster string
		answer  any
		want    Cluster
		err     string
	}{
		"as the tool prints it":            {"web", testdata(t, "gke-get.json"), running("web", nil), ""},
		"being changed":                    {"web", as("gke-get.json", "RUNNING", "RECONCILING"), running("web", func(c *Cluster) { c.State = "reconciling" }), ""},
		"being created":                    {"web", `{"status": "PROVISIONING"}`, running("web", func(c *Cluster) { c.State, c.Ready = "provisioning", false }), ""},
		"in trouble":                       {"web", as("gke-get.json", "RUNNING", "DEGRADED"), running("web", func(c *Cluster) { c.State, c.Ready = "degraded", false }), ""},
		"private":                          {"inner", testdata(t, "gke-get-inner.json"), running("inner", func(c *Cluster) { c.Inside = true }), ""},
		"private, as older answers say":    {"inner", `{"status": "RUNNING", "endpoint": "10.0.0.2", "privateClusterConfig": {"privateEndpoint": "10.0.0.2"}}`, running("inner", func(c *Cluster) { c.Inside = true }), ""},
		"private, as newer answers say":    {"inner", `{"status": "RUNNING", "endpoint": "10.0.0.2", "controlPlaneEndpointsConfig": {"ipEndpointsConfig": {"enabled": true, "privateEndpoint": "10.0.0.2"}}}`, running("inner", func(c *Cluster) { c.Inside = true }), ""},
		"private, with a name for outside": {"inner", as("gke-get-inner.json", `"dnsEndpointConfig": {`, outside), running("inner", func(c *Cluster) { c.Endpoint = "dns" }), ""},
		"public, with a name for outside":  {"web", as("gke-get.json", `"dnsEndpointConfig": {`, outside), running("web", nil), ""},
		"a name alone":                     {"dns", testdata(t, "gke-get-dns.json"), running("dns", nil), ""},
		"a name alone, for inside":         {"dns", as("gke-get-dns.json", `"allowExternalTraffic": true`, `"allowExternalTraffic": false`), running("dns", func(c *Cluster) { c.Inside = true }), ""},
		"no such cluster":                  {"nosuch", failed(testdata(t, "gke-nosuch.txt")), Cluster{}, "gcloud: Not found: projects/shop-dev/locations/us-central1/clusters/nosuch (404, as " + jane + ")"},
		"the service is off":               {"web", failed(testdata(t, "gke-off.txt")), Cluster{}, "gcloud: Kubernetes Engine API has not been used in project no-api before or it is disabled. Enable it by visiting https://console.developers.google.com/apis/api/container.googleapis.com/overview?project=no-api then retry (403, as " + jane + ")"},
	} {
		o := &lines{t: t, answers: map[string]any{gkeDescribe(c.cluster): c.answer}}
		got, errs := gke.Get(context.Background(), o.run, Access{}, []string{at(c.cluster)})
		if got[0] != c.want || errText(errs[0]) != c.err {
			t.Errorf("%s: %+v, %v; want %+v, %s", name, got[0], errs[0], c.want, c.err)
		}
	}
}

// gcloud leaves the account out of the kubeconfig: kcx puts it in, where a profile
// names one, and leaves the file alone where none does.
func TestGKEFetched(t *testing.T) {
	file := filepath.Join(t.TempDir(), "kube.yaml")
	wrote := testdata(t, "gke-kubeconfig.yaml")
	put := func(s string) {
		t.Helper()
		if err := os.WriteFile(file, []byte(s), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	args := func() []string {
		t.Helper()
		cfg, err := kubeconfig.LoadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		return cfg.AuthInfos["gke_shop-dev_us-central1_web"].Exec.Args
	}
	put(wrote)
	if err := gke.Fetched(Access{}, web, file); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(file); string(got) != wrote {
		t.Errorf("changed without an account:\n%s", got)
	}
	for range 2 { // a second time adds nothing
		if err := gke.Fetched(Access{Account: jane}, web, file); err != nil || !slices.Equal(args(), []string{"--account=" + jane}) {
			t.Errorf("%v, %q", err, args())
		}
	}
	put(strings.Replace(wrote, "      command:", "      args:\n      - --use_application_default_credentials\n      command:", 1))
	if err := gke.Fetched(Access{Account: jane}, web, file); err != nil || !slices.Equal(args(), []string{"--use_application_default_credentials", "--account=" + jane}) {
		t.Errorf("%v, %q", err, args())
	}
	put("not: [a kubeconfig")
	if err := gke.Fetched(Access{Account: jane}, web, file); err == nil {
		t.Error("a file that cannot be read passed")
	}
}

func TestGKEWarning(t *testing.T) {
	file := filepath.Join("testdata", "gke-kubeconfig.yaml")
	asked := ""
	look := func(err error) func(string) (string, error) {
		return func(name string) (string, error) { asked = name; return name, err }
	}
	if got := gke.Warning(file, look(nil)); got != "" || asked != "/opt/homebrew/share/google-cloud-sdk/bin/gke-gcloud-auth-plugin" {
		t.Errorf("%q, looked for %q", got, asked)
	}
	if got := gke.Warning(file, look(errors.New("not found"))); !strings.HasSuffix(got, "install it with gcloud components install gke-gcloud-auth-plugin") {
		t.Errorf("%q", got)
	}
}

func TestGcloudMessage(t *testing.T) {
	for _, c := range []struct{ file, want, advice string }{
		{"gke-no-account.txt", "Your current active account [nosuch@example.com] does not have any valid credentials", gcloudSignIn},
		{"gke-revoked.txt", "There was a problem refreshing auth tokens for account " + jane + ": invalid_grant: Token has been expired or revoked", "sign in with gcloud auth activate-service-account --key-file=SERVICE_ACCOUNT_FILE_PATH"},
		{"gke-network.txt", `gcloud crashed (ConnectionError): HTTPConnectionPool(host='127.0.0.1', port=57551): Max retries exceeded (Caused by NewConnectionError("HTTPConnection(host='127.0.0.1', port=57551): Failed to establish a new connection: [Errno 61] Connection refused"))`, ""},
	} {
		if text, advice := gcloudMessage([]byte(testdata(t, c.file))); text != c.want || advice != c.advice {
			t.Errorf("%s: %q, %q; want %q, %q", c.file, text, advice, c.want, c.advice)
		}
	}
	// Who asked, in gcloud's own sentences.
	const (
		no = "ERROR: (gcloud.container.clusters.list) ResponseError: code=403, message=No. "
		as = "This command is authenticated as jane@example.com which is the active account specified by the [core/account] property"
	)
	for out, want := range map[string]string{
		"": "gcloud: failed (exit status 1)",
		"WARNING: x\r\nERROR: (gcloud.container.clusters.list) unrecognized arguments: --nosuch \r\n\r\nTo search the help text of gcloud commands, run:\r\n  gcloud help -- SEARCH_TERMS\r\n":                                                                         "gcloud: unrecognized arguments: --nosuch",
		"ERROR: (gcloud.container.clusters.list) Reauthentication failed. cannot prompt during non-interactive execution.\nPlease run:\n\n  $ gcloud auth login\n\nto obtain new credentials.\n":                                                                       "gcloud: Reauthentication failed. cannot prompt during non-interactive execution; sign in with gcloud auth login",
		"ERROR: (gcloud.container.clusters.list) ResponseError: code=403, message=This API method requires billing to be enabled. Please enable billing on project #x by visiting https://e.x/y then retry. If you enabled billing for this project recently, wait.\n": "gcloud: This API method requires billing to be enabled. Please enable billing on project #x by visiting https://e.x/y then retry (403)",
		no + as + ".": "gcloud: No (403, as jane@example.com)",
		no + as + ". Impersonation is used to impersonate robot@x.iam.gserviceaccount.com.":                                                "gcloud: No (403, as robot@x.iam.gserviceaccount.com through jane@example.com)",
		no + as + ". Impersonation is used to impersonate robot@x.iam.gserviceaccount.com via delegate chain: a@x.example, b@x.example.":   "gcloud: No (403, as robot@x.iam.gserviceaccount.com through jane@example.com)",
		no + "This command is authenticated with an access token from the CLOUDSDK_AUTH_ACCESS_TOKEN environment variable.":                "gcloud: No (403, with an access token)",
		no + "This command is authenticated as jane@example.com using the credentials in /x/key.json, specified by the [auth/x] property.": "gcloud: No (403, as jane@example.com)",
		"env: python3: No such file or directory\n":                   "gcloud: env: python3: No such file or directory",
		"ERROR: (gcloud.container.clusters.list) One.\nERROR: Two.\n": "gcloud: One",
	} {
		if got := gke.Failed([]byte(out), errors.New("exit status 1")).Error(); got != want {
			t.Errorf("%q: %q, want %q", out, got, want)
		}
	}
}
