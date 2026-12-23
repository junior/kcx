package cloud

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
)

// oke is Oracle Kubernetes Engine, through Oracle Cloud's command line, oci.
var oke = &Cloud{
	Name:       "oci",
	Kind:       "oke",
	Title:      "Oracle Cloud",
	Label:      "Oracle Cloud (OKE)",
	Color:      "cyan",
	Tool:       "oci",
	IDForm:     ocidForm,
	Endpoints:  []string{"public", "private", "vcn-hostname", "legacy"},
	AccountVar: "OCI_CLI_PROFILE",
	AuthVar:    "OCI_CLI_AUTH",
	Region:     okeRegion,
	fetchArgs:  okeFetchArgs,
	list:       okeList,
	get:        okeGet,
	message:    ociMessage,
}

const ocidForm = "ocid1.cluster.REALM.REGION.UNIQUE"

const (
	ociSignIn     = "sign in with oci setup config (an API key) or oci session authenticate (a browser, used with --auth security_token)"
	ociPassphrase = "give it to oci in OCI_CLI_PASSPHRASE, or as pass_phrase in its config file"
	// ociNoTenancy is a list of the regions without a config file.
	ociNoTenancy = "it finds no config file that names a tenancy"
)

// clusterOCID is ocidForm as a pattern, with room for the part Oracle reserves
// between the last two.
var clusterOCID = regexp.MustCompile(`^ocid1\.cluster\.[a-z0-9]+\.([a-z0-9]+(?:-[a-z0-9]+)*)(?:\.[A-Za-z0-9_-]+)+$`)

// regionCodes are the two regions whose ids carry a code instead of the name.
var regionCodes = map[string]string{"iad": "us-ashburn-1", "phx": "us-phoenix-1"}

func okeRegion(id string) (string, bool) {
	m := clusterOCID.FindStringSubmatch(id)
	if m == nil || len(id) > 255 { // the length Oracle's API allows
		return "", false
	}
	if name, ok := regionCodes[m[1]]; ok {
		return name, true
	}
	return m[1], true
}

// ociRetries is how often oci tries a call: enough for a moment of "too many
// requests", and over in seconds where a region cannot be reached. Its own
// default keeps trying for minutes.
const ociRetries = "3"

// ociJSON are the options for an answer kcx can read, whatever the user's own
// settings of oci say about the output; the empty query undoes one set there.
var ociJSON = []string{"--output", "json", "--query", ""}

// oci is a command line of oci's with the account to use. Without one oci takes
// its own default, and with neither a profile nor --auth it signs in with the
// API key its config file names.
func oci(a Access, words ...string) []string {
	args := append([]string{"oci"}, words...)
	if a.Auth != "" {
		args = append(args, "--auth", a.Auth)
	}
	if a.Account != "" {
		args = append(args, "--profile", a.Account)
	}
	return append(args, "--max-retries", ociRetries)
}

// okeEndpoints are Oracle's words for the endpoint a kubeconfig points at.
var okeEndpoints = map[string]string{
	"":             "PUBLIC_ENDPOINT",
	"public":       "PUBLIC_ENDPOINT",
	"private":      "PRIVATE_ENDPOINT",
	"vcn-hostname": "VCN_HOSTNAME",
	"legacy":       "LEGACY_KUBERNETES",
}

// okeFetchArgs has oci write the account and the way to sign in into the
// kubeconfig (--with-auth-context), so OCI_CLI_PROFILE in another shell cannot
// send kubectl there as someone else.
func okeFetchArgs(a Access, id, endpoint, out string) []string {
	region, _ := okeRegion(id)
	return oci(a, "ce", "cluster", "create-kubeconfig", "--cluster-id", id, "--region", region,
		"--file", out, "--token-version", "2.0.0", "--kube-endpoint", okeEndpoints[endpoint], "--with-auth-context")
}

// okeList asks which regions the account uses, alone, so that a sign-in that
// does not work is reported once; then it searches each region, side by side.
func okeList(ask ask, a Access, regions []string) (Listing, error) {
	if len(regions) == 0 {
		var ans struct {
			Data []struct {
				Name   string `json:"region-name"`
				Status string `json:"status"`
			} `json:"data"`
		}
		if err := ask(&ans, append(oci(a, "iam", "region-subscription", "list"), ociJSON...)); err != nil {
			f := (*Failure)(nil)
			switch {
			case !errors.As(err, &f) || f.Advice == "":
			case f.Text == ociNoTenancy && (strings.HasSuffix(a.Auth, "_principal") || a.Auth == "oke_workload_identity"):
				err = &Failure{Tool: f.Tool, Text: f.Text} // a machine signs in without a config file
			default:
				return Listing{}, err
			}
			return Listing{}, fmt.Errorf("cannot list the regions this account uses, so name one with --region: %w", err)
		}
		for _, r := range ans.Data {
			if r.Status == "READY" {
				regions = append(regions, r.Name)
			}
		}
		if len(regions) == 0 {
			return Listing{}, errors.New("oci names no region that this account uses: name one with --region")
		}
	}
	type answer struct {
		clusters []Cluster
		err      error
	}
	answers := make([]answer, len(regions))
	sideBySide(len(regions), func(i int) {
		answers[i].clusters, answers[i].err = okeSearch(ask, a, regions[i])
	})
	l := Listing{Regions: regions}
	seen := map[string]bool{}
	for i, ans := range answers {
		if ans.err != nil {
			l.Missed = append(l.Missed, Missed{Region: regions[i], Err: ans.err})
		}
		for _, c := range ans.clusters {
			if !seen[c.ID] {
				seen[c.ID] = true
				l.Clusters = append(l.Clusters, c)
			}
		}
	}
	return l, nil
}

// maxPages bounds a listing of one region: 50 pages hold 50,000 clusters.
const maxPages = 50

// okeSearch lists the clusters of one region, through Oracle's search, which
// covers every compartment the account may see. Clusters that are deleted, which
// the search goes on naming for a while, are left out. What was found comes back
// beside an error too.
func okeSearch(ask ask, a Access, region string) ([]Cluster, error) {
	if !ValidRegion(region) {
		return nil, fmt.Errorf("%s is not the name of a region", oneLine(region))
	}
	var found []Cluster
	odd, page := "", ""
	for range maxPages {
		var ans struct {
			Data struct {
				Items []struct {
					ID    string `json:"identifier"`
					Name  string `json:"display-name"`
					State string `json:"lifecycle-state"`
				} `json:"items"`
			} `json:"data"`
			Next string `json:"opc-next-page"`
		}
		args := append(oci(a, "search", "resource", "structured-search", "--query-text", "query clusterscluster resources",
			"--region", region, "--limit", "1000"), ociJSON...)
		if page != "" {
			args = append(args, "--page", page)
		}
		if err := ask(&ans, args); err != nil {
			return found, err
		}
		for _, it := range ans.Data.Items {
			state := strings.ToLower(it.State)
			if state == "deleted" || state == "deleting" {
				continue
			}
			home, ok := okeRegion(it.ID)
			if !ok {
				odd = it.ID
				continue
			}
			found = append(found, Cluster{ID: it.ID, Name: it.Name, Region: home, State: state})
		}
		if page = ans.Next; page == "" {
			break
		}
	}
	slices.SortFunc(found, func(x, y Cluster) int {
		if n := strings.Compare(x.Name, y.Name); n != 0 {
			return n
		}
		return strings.Compare(x.ID, y.ID)
	})
	switch {
	case page != "":
		return found, fmt.Errorf("more than %d pages of clusters; the rest is not shown", maxPages)
	case odd != "":
		return found, fmt.Errorf("a cluster has an id kcx does not know the form of: %s", oneLine(odd))
	}
	return found, nil
}

// okeGet describes one cluster, and picks the endpoint a fetch must name: the
// public one where there is one, else the private one, else the one Oracle calls
// legacy, of old clusters whose API server is not in the customer's network.
func okeGet(ask ask, a Access, id string) (Cluster, error) {
	region, ok := okeRegion(id)
	if !ok {
		return Cluster{}, fmt.Errorf("%s is not the id of a cluster (%s)", oneLine(id), ocidForm)
	}
	var ans struct {
		Data struct {
			ID        string `json:"id"`
			Name      string `json:"name"`
			State     string `json:"lifecycle-state"`
			Endpoints struct {
				Legacy  string `json:"kubernetes"`
				Public  string `json:"public-endpoint"`
				Private string `json:"private-endpoint"`
			} `json:"endpoints"`
			Config struct {
				Public bool `json:"is-public-ip-enabled"`
			} `json:"endpoint-config"`
		} `json:"data"`
	}
	if err := ask(&ans, append(oci(a, "ce", "cluster", "get", "--cluster-id", id, "--region", region), ociJSON...)); err != nil {
		return Cluster{}, err
	}
	d := ans.Data
	if d.ID != id {
		return Cluster{}, &Failure{Tool: "oci", Text: "its answer describes another cluster, or none"}
	}
	c := Cluster{ID: id, Name: d.Name, Region: region, State: strings.ToLower(d.State)}
	switch {
	case d.Endpoints.Public != "" || d.Config.Public:
	case d.Endpoints.Private != "":
		c.Endpoint = "private"
	case d.Endpoints.Legacy != "":
		c.Endpoint = "legacy"
	}
	return c, nil
}

// ociMessage finds oci's message in what a failed run wrote, and what to do when
// it could not sign in. An error of the service, or of the network, is a heading
// and a JSON object with a message; one of oci's own is a line that starts with
// ERROR: or Error:. A key without a label adds a line of warning before either.
func ociMessage(output []byte) (text, advice string) {
	for i := 0; i < len(output); {
		if output[i] == '{' {
			var e struct {
				Code    string `json:"code"`
				Message string `json:"message"`
				Status  int    `json:"status"`
			}
			if json.NewDecoder(bytes.NewReader(output[i:])).Decode(&e) == nil && e.Message != "" {
				if e.Status == 0 {
					// The network's: the first sentence says it, the rest is about writes.
					first, _, _ := strings.Cut(e.Message, ". ")
					return strings.TrimSuffix(first, "."), ""
				}
				if e.Status == 401 {
					advice = ociSignIn
				}
				return fmt.Sprintf("%s (%d %s)", strings.TrimSuffix(e.Message, "."), e.Status, e.Code), advice
			}
		}
		n := bytes.IndexByte(output[i:], '\n') // the next line
		if n < 0 {
			break
		}
		i += n + 1
	}
	for line := range strings.Lines(string(output)) {
		line = strings.TrimSpace(line)
		for _, head := range []string{"ERROR: ", "Error: "} {
			rest, ok := strings.CutPrefix(line, head)
			switch {
			case !ok:
				continue
			case strings.Contains(rest, "--tenancy-id"):
				return ociNoTenancy, ociSignIn
			case strings.Contains(rest, "config file"), strings.Contains(rest, "Config value"), strings.Contains(rest, "session"):
				advice = ociSignIn
			}
			rest, _, _ = strings.Cut(rest, " For more info") // an address follows
			return rest, advice
		}
		if strings.HasPrefix(line, "Private key passphrase:") {
			return "it asks for the passphrase of the API key", ociPassphrase
		}
		if line != "" && !strings.HasPrefix(line, "Warning: ") {
			text = line
		}
	}
	return text, ""
}
