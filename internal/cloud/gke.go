package cloud

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/junior/kcx/v2/internal/kubeconfig"
)

// gke is Google Kubernetes Engine, through Google Cloud's command line, gcloud.
var gke = &Cloud{
	Name:        "gcp",
	Kind:        "gke",
	Title:       "Google Cloud",
	Label:       "Google Cloud (GKE)",
	Color:       "green",
	Tool:        "gcloud",
	IDForm:      "projects/PROJECT/locations/LOCATION/clusters/NAME",
	IDStarts:    []string{"projects/", "//", "https://", "gke_"},
	Endpoints:   []string{"public", "private", "dns"},
	Place:       "project",
	PlaceForm:   "my-project-123456",
	ValidPlace:  projectID.MatchString,
	AccountVars: []string{"CLOUDSDK_CORE_ACCOUNT"},
	ChooserVar:  "CLOUDSDK_ACTIVE_CONFIG_NAME",
	Env: map[string]string{
		// gcloud would ask before it signs in again, or enables an API.
		"CLOUDSDK_CORE_DISABLE_PROMPTS":             "1",
		"CLOUDSDK_CORE_SHOULD_PROMPT_TO_ENABLE_API": "false",
		// The user's settings may have it print nothing at all, and succeed.
		"CLOUDSDK_CORE_USER_OUTPUT_ENABLED": "true",
		"CLOUDSDK_CORE_VERBOSITY":           "warning",
		// Without the plugin it writes a sign-in that kubectl no longer has.
		"USE_GKE_GCLOUD_AUTH_PLUGIN": "True",
	},
	Parse:     gkeParse,
	fetchArgs: gkeFetchArgs,
	list:      gkeList,
	chosen:    gkeChosen,
	get:       gkeGet,
	message:   gcloudMessage,
	partial:   gcloudPartial,
	fetched:   gkeFetched,
	warning:   gkeWarning,
}

const gcloudSignIn = "sign in with gcloud auth login"

// The parts of an id. A project has a number too, which kcx does not take: one
// cluster would have two ids.
const (
	projectForm  = `(?:[a-z0-9][a-z0-9.-]{0,62}:)?[a-z](?:[a-z0-9-]{0,61}[a-z0-9])?`
	locationForm = `[a-z]+(?:-[a-z0-9]+)+`
	gkeNameForm  = `[a-z](?:[a-z0-9-]{0,61}[a-z0-9])?`
)

var (
	projectID = regexp.MustCompile(`^` + projectForm + `$`)
	// clusterPath is an id as Google's API has it, alone or in a link, and
	// clusterEntry what gcloud calls the cluster in a kubeconfig.
	clusterPath  = regexp.MustCompile(`^(?:https://container\.googleapis\.com/v1(?:beta1)?/|//container\.googleapis\.com/)?projects/(` + projectForm + `)/(?:locations|zones)/(` + locationForm + `)/clusters/(` + gkeNameForm + `)$`)
	clusterEntry = regexp.MustCompile(`^gke_(` + projectForm + `)_(` + locationForm + `)_(` + gkeNameForm + `)$`)
)

func gkeParse(id string) (Ref, bool) {
	m := clusterPath.FindStringSubmatch(id)
	if m == nil {
		m = clusterEntry.FindStringSubmatch(id)
	}
	if m == nil {
		return Ref{}, false
	}
	project, location, name := m[1], m[2], m[3]
	return Ref{
		ID:    "projects/" + project + "/locations/" + location + "/clusters/" + name,
		Where: location, Tags: []string{location, project, project + "-" + location},
		name: name, region: location, scope: project, home: project,
	}, true
}

// gcloud is a command line of gcloud's with the account to use, one of those it is
// signed in to. Without one it takes the one it calls active.
func gcloud(a Access, words ...string) []string {
	args := append([]string{"gcloud"}, words...)
	if a.Account != "" {
		args = append(args, "--account="+a.Account)
	}
	return args
}

// gkeFetchArgs has gcloud write the kubeconfig, which it does to the file that
// KUBECONFIG names.
func gkeFetchArgs(a Access, r Ref, endpoint, _ string) []string {
	args := gcloud(a, "container", "clusters", "get-credentials", r.name, "--location="+r.region, "--project="+r.scope)
	switch endpoint {
	case "private":
		args = append(args, "--internal-ip")
	case "dns":
		args = append(args, "--dns-endpoint")
	}
	return args
}

// gcloudCurrent asks gcloud which account and project it calls current.
func gcloudCurrent(ask ask) (account, project string, err error) {
	var ans struct {
		Core struct {
			Account string `json:"account"`
			Project string `json:"project"`
		} `json:"core"`
	}
	err = ask(&ans, gcloud(Access{}, "config", "list", "core/", "--format=json"))
	return ans.Core.Account, ans.Core.Project, err
}

// gkeChosen is the account of the configuration that is active.
func gkeChosen(ask ask) (string, error) {
	account, _, err := gcloudCurrent(ask)
	return account, err
}

// gkeList asks each project for its clusters, side by side: those named, or the
// one that gcloud calls current. An account may see hundreds, so kcx does not go
// through them all.
func gkeList(ask ask, a Access, projects []string) (Listing, error) {
	var notes []string
	if len(projects) == 0 {
		account, p, err := gcloudCurrent(ask)
		switch {
		case err != nil:
			return Listing{}, err
		case p == "" && account == "" && a.Account == "":
			return Listing{}, &Failure{Tool: "gcloud", Text: "it is signed in to no account", Advice: gcloudSignIn}
		case p == "":
			return Listing{}, errors.New("gcloud has no current project: name one with --project")
		case !projectID.MatchString(p):
			return Listing{}, fmt.Errorf("gcloud's current project is %s, which is not a project's id: name one with --project", oneLine(p))
		}
		projects = []string{p}
		notes = append(notes, "looking in "+p+" alone, gcloud's current project: --project names another")
	}
	places := make([]place, len(projects))
	for i, p := range projects {
		places[i] = place{name: p, id: p, home: p}
	}
	l := gather(places, func(p place) ([]Cluster, error) { return gkeIn(ask, a, p.id) })
	l.Notes = append(notes, l.Notes...)
	return l, nil
}

// gkeOff is Google's message where the service that runs clusters was never used
// in a project, or is switched off. That need not be the project asked about: it
// may be the one a service account belongs to, or the one that pays for the call.
var gkeOff = regexp.MustCompile(`API has not been used in project (\S+) before or it is disabled`)

func gkeIn(ask ask, a Access, project string) ([]Cluster, error) {
	var ans []struct {
		Name     string `json:"name"`
		Location string `json:"location"`
		Status   string `json:"status"`
	}
	err := ask(&ans, gcloud(a, "container", "clusters", "list", "--project="+project, "--format=json"))
	if f := (*Failure)(nil); errors.As(err, &f) {
		if m := gkeOff.FindStringSubmatch(f.Text); m != nil && (m[1] == project || m[1] == gkeNumber(ask, a, project)) {
			return nil, unused("its Kubernetes Engine API is not enabled, so it has no clusters")
		}
	}
	if err == nil && ans == nil {
		err = &Failure{Tool: "gcloud", Text: "its answer holds no list of clusters"}
	}
	var found []Cluster
	for _, x := range ans {
		r, ok := gkeParse("projects/" + project + "/locations/" + x.Location + "/clusters/" + x.Name)
		state := strings.ToLower(x.Status)
		switch {
		case !ok:
			err = fmt.Errorf("a cluster has a name or a location kcx does not know the form of: %s", oneLine(x.Name+" "+x.Location))
		case state != "stopping":
			found = append(found, Cluster{ID: r.ID, Name: x.Name, Region: x.Location, State: state})
		}
	}
	return found, err
}

// gkeNumber is a project's number, by which Google names the project in some of its
// messages, or "" where this sign-in may not see it.
func gkeNumber(ask ask, a Access, project string) string {
	var ans struct {
		Number json.Number `json:"projectNumber"`
	}
	if err := ask(&ans, gcloud(a, "projects", "describe", project, "--format=json")); err != nil {
		return ""
	}
	return ans.Number.String()
}

// gkeGet describes one cluster. gcloud takes its endpoint, an address that may be
// one of its network's, or its DNS name where it has no address; a name that
// answers from outside is the better choice for the first of these.
func gkeGet(ask ask, a Access, r Ref) (Cluster, error) {
	var d struct {
		Status   string `json:"status"`
		Endpoint string `json:"endpoint"`
		Private  struct {
			Endpoint string `json:"privateEndpoint"`
		} `json:"privateClusterConfig"`
		Control struct {
			DNS struct {
				Outside bool `json:"allowExternalTraffic"`
			} `json:"dnsEndpointConfig"`
			IP *struct {
				Enabled bool   `json:"enabled"`
				Private string `json:"privateEndpoint"`
			} `json:"ipEndpointsConfig"`
		} `json:"controlPlaneEndpointsConfig"`
	}
	if err := ask(&d, gcloud(a, "container", "clusters", "describe", r.name, "--location="+r.region, "--project="+r.scope, "--format=json")); err != nil {
		return Cluster{}, err
	}
	c := Cluster{ID: r.ID, Name: r.name, Region: r.region, State: strings.ToLower(d.Status)}
	c.Ready = c.State == "running" || c.State == "reconciling"
	ip := d.Control.IP
	private := d.Endpoint != "" && (d.Endpoint == d.Private.Endpoint || ip != nil && d.Endpoint == ip.Private)
	switch {
	case ip != nil && !ip.Enabled:
		c.Inside = !d.Control.DNS.Outside
	case private && d.Control.DNS.Outside:
		c.Endpoint = "dns"
	case private:
		c.Inside = true
	}
	return c, nil
}

// gkeFetched has kubectl sign in with the account the cluster was fetched with.
// gcloud leaves it out of the kubeconfig, and its plugin would take whichever is
// active when kubectl runs.
func gkeFetched(a Access, _ Ref, file string) error {
	if a.Account == "" {
		return nil
	}
	cfg, err := kubeconfig.LoadFile(file)
	if err != nil {
		return err
	}
	for _, u := range cfg.AuthInfos {
		if u.Exec != nil && !slices.ContainsFunc(u.Exec.Args, func(s string) bool { return strings.HasPrefix(s, "--account") }) {
			u.Exec.Args = append(u.Exec.Args, "--account="+a.Account)
		}
	}
	return kubeconfig.WriteFile(file, cfg)
}

// gkeWarning is about the program that gets kubectl a token with gcloud's sign-in:
// a part of gcloud's that is installed on its own. gcloud finds it off PATH too.
func gkeWarning(_ []string, found bool) string {
	if found {
		return ""
	}
	return "kubectl signs in to it with gke-gcloud-auth-plugin, which gcloud does not find: install it with gcloud components install gke-gcloud-auth-plugin"
}

// gcloudPartial finds the zones that a list says nothing of: gcloud warns of them,
// and succeeds.
func gcloudPartial(stderr []byte) error {
	if m := gcloudMissing.FindSubmatch(stderr); m != nil {
		return &Failure{Tool: "gcloud", Text: "no answer from " + oneLine(string(m[1]))}
	}
	return nil
}

var (
	gcloudMissing = regexp.MustCompile(`WARNING: The following zones did not respond: (.+?)\. List results`)
	gcloudError   = regexp.MustCompile(`^ERROR: (?:\(gcloud[\w.-]*\) )?(?:ResponseError: code=(\d+), message=)?(.+)$`)
	// gcloudAs is what gcloud adds where a service said no: who asked, and as whom
	// where that was in the name of a service account. gcloudAgain is what the
	// service adds.
	gcloudAs    = regexp.MustCompile(` This command is authenticated (as \S+|with an access token) .*?(?: Impersonation is used to impersonate (\S+?)(?: via delegate chain: .*)?\.)?$`)
	gcloudAgain = regexp.MustCompile(` If you enabled (?:this API|billing).*$`)
	// gcloudToken is how gcloud reports that a sign-in was not renewed.
	gcloudToken = regexp.MustCompile(`^(There was a problem refreshing .*?): \('(.*?)', .*$`)
)

// gcloudMessage finds gcloud's message in what a failed run wrote: the first line
// that begins with ERROR, else the last. The code and the account come after it
// where a service said no. For a sign-in that is over gcloud prints the command
// that renews it on a line of its own.
func gcloudMessage(output []byte) (text, advice string) {
	last, code := "", ""
	for line := range strings.Lines(string(output)) {
		if line = strings.TrimSpace(line); line == "" {
			continue
		}
		last = line
		if m := gcloudError.FindStringSubmatch(line); m != nil && text == "" {
			code, text = m[1], m[2]
		}
		if command, ok := strings.CutPrefix(line, "$ gcloud auth "); ok && advice == "" {
			advice = "sign in with gcloud auth " + oneLine(command)
		}
	}
	if text == "" {
		text = last
	}
	who := gcloudAs.FindStringSubmatch(text)
	text = gcloudAgain.ReplaceAllString(gcloudAs.ReplaceAllString(text, ""), "")
	text = strings.TrimSuffix(gcloudToken.ReplaceAllString(azURL.ReplaceAllString(text, ""), "$1: $2"), ".")
	if code != "" {
		switch {
		case who != nil && who[2] != "":
			code += ", as " + who[2] + " through " + strings.TrimPrefix(who[1], "as ")
		case who != nil:
			code += ", " + who[1]
		}
		text += " (" + code + ")"
	}
	if advice == "" && strings.HasPrefix(code, "401") {
		advice = gcloudSignIn
	}
	return text, advice
}
