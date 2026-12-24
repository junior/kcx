package cli

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
)

const gcloudJane = "jane@example.com"

// gcloudLines answers for a sign-in whose current project is shop-dev, and the
// clusters in each project as "LOCATION/NAME" or "LOCATION/NAME STATUS". One
// named inner has no public endpoint, and one named outer has a DNS name beside
// that. extra ends each command.
func gcloudLines(t *testing.T, projects map[string][]string, extra string) *toolLines {
	l := &toolLines{t: t, answers: map[string]string{
		"gcloud config list core/ --format=json": `{"core": {"account": "` + gcloudJane + `", "project": "shop-dev"}}`,
	}}
	for project, clusters := range projects {
		list := []map[string]string{}
		for _, c := range clusters {
			where, status, _ := strings.Cut(c+" RUNNING", " ")
			status, _, _ = strings.Cut(status, " ")
			location, name, _ := strings.Cut(where, "/")
			list = append(list, map[string]string{"name": name, "location": location, "status": status})
			endpoint, dns := "203.0.113.10", "false"
			if name == "inner" || name == "outer" {
				endpoint = "10.0.0.2"
			}
			if name == "outer" {
				dns = "true"
			}
			l.answers["gcloud container clusters describe "+name+" --location="+location+" --project="+project+" --format=json"+extra] =
				`{"status": "` + status + `", "endpoint": "` + endpoint + `", "privateClusterConfig": {"privateEndpoint": "10.0.0.2"}, "controlPlaneEndpointsConfig": {"dnsEndpointConfig": {"allowExternalTraffic": ` + dns + `}}}`
		}
		b, _ := json.Marshal(list)
		l.answers["gcloud container clusters list --project="+project+" --format=json"+extra] = string(b)
	}
	return l
}

// kcx cloud gcp: the clusters of gcloud's current project, or of those named. Two
// of a name are told apart by what differs: the location, the project, or both.
func TestCloudGoogle(t *testing.T) {
	e, l := cloudFixture(t)
	all := map[string][]string{
		"shop-dev":  {"us-central1/web", "europe-west1-b/web", "us-central1/inner", "us-central1/going STOPPING"},
		"shop-prod": {"us-central1/web PROVISIONING", "us-central1/outer"},
		"shop-test": {"us-east1/api"},
	}
	names := func(args ...string) (string, result) {
		r := kcxCloud(gcloudLines(t, all, "").run, e, l, noTerminal, append([]string{"gcp"}, args...)...)
		var names []string
		for line := range strings.Lines(r.out) {
			names = append(names, strings.Fields(line)[0])
		}
		return strings.Join(names, " "), r
	}
	got, r := names()
	if got != "NAME inner web-europe-west1-b web-us-central1" || r.err != "" ||
		!strings.HasPrefix(r.errs, "kcx: asking Google Cloud for its clusters\nkcx: looking in shop-dev alone, gcloud's current project: --project names another\nkcx: nothing was added") {
		t.Errorf("%s: %+v", got, r)
	}
	if got, r := names("--project=shop-prod", "--project", "shop-test"); got != "NAME outer web api" || strings.Contains(r.errs, "current project") {
		t.Errorf("%s: %+v", got, r)
	}
	if got, _ := names("--project=shop-dev", "--project=shop-prod"); got != "NAME inner web-shop-dev-europe-west1-b web-shop-dev-us-central1 outer web-shop-prod-us-central1" {
		t.Errorf("%s", got)
	}
	all["shop-dev"] = []string{"us-central1/web", "us-central1/inner"}
	if got, _ := names("--project=shop-dev", "--project=shop-prod"); got != "NAME inner web-shop-dev outer web-shop-prod" {
		t.Errorf("%s", got)
	}

	path := filepath.Join(l.Profiles, "cloud.toml")
	_, r = names("--project=shop-dev", "--project=shop-prod", "web-shop-prod", "inner", "outer")
	if want := "kcx: added web-shop-prod, inner, outer to " + path + "\nkcx: web-shop-prod is web in Google Cloud\nkcx: web-shop-prod may not be ready: Google Cloud calls it provisioning\n" +
		"kcx: inner has no public endpoint: it answers only from inside its network\nkcx: kcx NAME switches to one of them, and fetches it the first time\n"; r.err != "" || r.out != want {
		t.Errorf("%+v\nwant\n%s", r, want)
	}
	if got := readTestFile(t, path); got != cloudHead+`
[provider.gcp]
kind = "gke"

[group.gcp]
label    = "Google Cloud (GKE)"
color    = "green"
provider = "gcp"

# "web" in Google Cloud
[cluster.web-shop-prod]
group = "gcp"
site  = "us-central1"
id    = "projects/shop-prod/locations/us-central1/clusters/web"

[cluster.inner]
group = "gcp"
site  = "us-central1"
id    = "projects/shop-dev/locations/us-central1/clusters/inner"

[cluster.outer]
group    = "gcp"
site     = "us-central1"
id       = "projects/shop-prod/locations/us-central1/clusters/outer"
endpoint = "dns"
` {
		t.Errorf("cloud.toml:\n%s", got)
	}

	// An id counts in any of its forms. A project that was not asked says nothing of
	// the clusters kcx has from it.
	for _, id := range []string{"gke_shop-prod_us-central1_web", "https://container.googleapis.com/v1/projects/shop-prod/zones/us-central1/clusters/web"} {
		if _, r := names(id); r.err != "" || !strings.HasPrefix(r.errs, "kcx: in kcx already: web-shop-prod (") {
			t.Errorf("%s: %+v", id, r)
		}
	}
	all["shop-dev"] = nil
	if _, r := names("--project=shop-prod"); r.err != "" || strings.Contains(r.errs, "does not list") {
		t.Errorf("%+v", r)
	}
	if _, r := names("--project=shop-prod", "--project=shop-dev"); r.err != "" || strings.Count(r.errs, "does not list") != 1 || !strings.Contains(r.errs, "does not list inner") {
		t.Errorf("%+v", r)
	}
	if _, r := names(); r.err != "" || strings.Count(r.errs, "does not list") != 1 || !strings.Contains(r.errs, "Google Cloud does not list inner: if it is gone") ||
		!strings.HasSuffix(r.errs, "kcx: Google Cloud lists no cluster in shop-dev; for one whose id you have: kcx cloud gcp ID\n") {
		t.Errorf("%+v", r)
	}
}

// An account named here, or in this shell, goes into the profile, and into every
// command that asks Google something.
func TestCloudGoogleAccount(t *testing.T) {
	e, l := cloudFixture(t)
	f := gcloudLines(t, map[string][]string{"shop-dev": {"us-central1/web"}}, " --account="+gcloudJane)
	r := kcxCloud(f.run, e, l, noTerminal, "gke", "web", "--account="+gcloudJane, "--dry-run")
	if want := `
[provider."gcp-jane-example.com"]
kind    = "gke"
account = "jane@example.com"

[group."gcp-jane-example.com"]
label    = "Google Cloud (GKE), jane@example.com"
`; r.err != "" || !strings.Contains(r.out, want) {
		t.Errorf("%+v", r)
	}
	e["CLOUDSDK_CORE_ACCOUNT"] = gcloudJane
	if again := kcxCloud(f.run, e, l, noTerminal, "gke", "web", "--dry-run"); again != r {
		t.Errorf("%+v\nwant\n%+v", again, r)
	}

	// So does the account of a configuration that this shell chose, which gcloud
	// says, for an id too; where the account is named already it is not asked.
	const ask = "gcloud config list core/ --format=json"
	e["CLOUDSDK_ACTIVE_CONFIG_NAME"] = "work"
	id := "projects/shop-dev/locations/us-central1/clusters/web"
	for _, c := range []struct {
		account string
		args    []string
		asked   int
	}{{"", []string{"web"}, 2}, {"", []string{id}, 1}, {gcloudJane, []string{id}, 0}, {"", []string{id, "--account=" + gcloudJane}, 0}} {
		e["CLOUDSDK_CORE_ACCOUNT"], f.asked = c.account, nil
		got := kcxCloud(f.run, e, l, noTerminal, append([]string{"gke", "--dry-run"}, c.args...)...)
		n := 0
		for _, line := range f.asked {
			if line == ask {
				n++
			}
		}
		if got.err != "" || got.out != r.out || n != c.asked {
			t.Errorf("%q %q: %+v, asked %q", c.account, c.args, got, f.asked)
		}
	}
	e["CLOUDSDK_CORE_ACCOUNT"] = ""
	for answer, want := range map[string]string{
		"!ERROR: (gcloud.config.list) No such configuration.\n": "gcloud: No such configuration",
		`{"core": {"account": "--debug"}}`:                      "account \"--debug\" is not an account's name",
	} {
		f.answers[ask], f.asked = answer, nil
		if got := kcxCloud(f.run, e, l, noTerminal, "gke", id); !strings.Contains(got.err, want) || len(f.asked) != 1 {
			t.Errorf("%s: %+v, asked %q", answer, got, f.asked)
		}
	}
}

// A kube file that gcloud wrote is known by the names in it.
func TestCloudGoogleKubeFile(t *testing.T) {
	e, l := cloudFixture(t)
	const entry = "gke_shop-dev_us-central1_web"
	writeKubeconfig(t, l.PermFile("front"), entry, entry, entry, "https://203.0.113.10", "")
	r := kcxCloud(gcloudLines(t, map[string][]string{"shop-dev": {"us-central1/web"}}, "").run, e, l, noTerminal, "gcp")
	if r.err != "" || !strings.Contains(r.out, "\nfront ") {
		t.Errorf("%+v", r)
	}
}

func TestCloudGoogleRefuses(t *testing.T) {
	e, l := cloudFixture(t)
	f := gcloudLines(t, nil, "")
	for arg, want := range map[string]string{
		"--region=us-east1":      "usage: Google Cloud has no --region: kcx cloud gcp takes --all, --account, --project, --readonly, --dry-run",
		"--auth=x":               "usage: Google Cloud has no --auth: kcx cloud gcp takes --all, --account, --project, --readonly, --dry-run",
		"--project=123456789012": "usage: --project takes one project, such as my-project-123456, and can be given again; not 123456789012",
		"--project=--all":        "usage: --project takes one project, such as my-project-123456, and can be given again; not --all",
		"projects/123456789012/locations/us-east1/clusters/web": "usage: projects/123456789012/locations/us-east1/clusters/web is not the id of a cluster in Google Cloud (projects/PROJECT/locations/LOCATION/clusters/NAME)",
	} {
		if r := kcxCloud(f.run, e, l, noTerminal, "gcp", arg); r.err != want || len(f.asked) != 0 {
			t.Errorf("%s: %+v, asked %q", arg, r, f.asked)
		}
	}
}
