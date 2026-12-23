package cloud

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/user"
	"regexp"
	"slices"
	"strings"
	"unicode"
)

// aks is Azure Kubernetes Service, through Azure's command line, az.
var aks = &Cloud{
	Name:       "azure",
	Kind:       "aks",
	Title:      "Azure",
	Label:      "Azure (AKS)",
	Color:      "blue",
	Tool:       "az",
	IDForm:     "/subscriptions/ID/resourceGroups/GROUP/providers/Microsoft.ContainerService/managedClusters/NAME",
	IDStarts:   []string{"/", "subscriptions/"},
	Place:      "subscription",
	PlaceForm:  "Pay-As-You-Go",
	ValidPlace: validSubscription,
	Env: map[string]string{
		// A group or a location that az is set to use by default, or remembers from the
		// last command in this directory, would narrow a list, and nothing would say so.
		"AZURE_DEFAULTS_GROUP":    "",
		"AZURE_DEFAULTS_LOCATION": "",
		"AZURE_LOCAL_CONTEXT_" + strings.ToUpper(azUser(os.Getenv)): "off",
		// azPartial reads a warning.
		"AZURE_CORE_ONLY_SHOW_ERRORS": "no",
	},
	Parse:     aksParse,
	fetchArgs: aksFetchArgs,
	list:      aksList,
	get:       aksGet,
	message:   azMessage,
	partial:   azPartial,
	warning:   aksWarning,
}

// azUser is the person at the machine as az, a program in Python, finds the name:
// az has a setting of its own for each.
func azUser(getenv func(string) string) string {
	for _, v := range []string{"LOGNAME", "USER", "LNAME", "USERNAME"} {
		if name := getenv(v); name != "" {
			return name
		}
	}
	if u, err := user.Current(); err == nil {
		return u.Username
	}
	return ""
}

const (
	azSignIn    = "sign in with az login"
	azKubelogin = "install Azure's kubelogin (github.com/Azure/kubelogin; Homebrew's kubelogin is another program)"
)

// clusterARM is the form of an id in lower case: Azure pays no regard to case, and
// writes one id in several. The first slash may be missing, since some shells of
// Windows make a path out of a word that begins with one.
var (
	clusterARM   = regexp.MustCompile(`^/?subscriptions/([0-9a-f-]{36})/resourcegroups/([-\p{L}\p{N}_.()]{0,89}[-\p{L}\p{N}_()])/providers/microsoft\.containerservice/managedclusters/([0-9a-z](?:[0-9a-z_-]{0,61}[0-9a-z])?)/?$`)
	subscription = regexp.MustCompile(`^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$`)
)

func aksParse(id string) (Ref, bool) {
	m := clusterARM.FindStringSubmatch(strings.ToLower(id))
	if m == nil || !subscription.MatchString(m[1]) {
		return Ref{}, false
	}
	sub, group, name := m[1], m[2], m[3]
	return Ref{
		ID:    "/subscriptions/" + sub + "/resourceGroups/" + group + "/providers/Microsoft.ContainerService/managedClusters/" + name,
		Where: "resource group " + group, Tags: []string{group, group + "-" + sub[:8]},
		name: name, group: group, scope: sub, home: sub,
	}, true
}

// validSubscription takes an id, or a name, which is any text: neither is passed
// to az, only the id of a subscription that az has.
func validSubscription(s string) bool {
	return !strings.HasPrefix(s, "-") && !strings.ContainsFunc(s, unicode.IsControl)
}

// az is a command line of az's, without its warnings. az has one sign-in for each
// of its subscriptions, and a cluster's id names the subscription.
func az(words ...string) []string {
	return append(append([]string{"az"}, words...), "--only-show-errors")
}

// errLeftOut is az's warning that its list of subscriptions is not all of them.
var errLeftOut = errors.New("az leaves out subscriptions that are not enabled: az account list --all shows them")

func azPartial(stderr []byte) error {
	if bytes.Contains(stderr, []byte("are skipped as they don't have 'Enabled' state")) {
		return errLeftOut
	}
	return nil
}

// azJSON is az for an answer kcx can read, whatever the user's settings say.
func azJSON(words ...string) []string { return append(az(words...), "--output=json") }

func aksFetchArgs(_ Access, r Ref, _, out string) []string {
	return az("aks", "get-credentials", "--name="+r.name, "--resource-group="+r.group, "--subscription="+r.scope, "--file="+out)
}

// aksList asks az which subscriptions it is signed in to, which it knows without
// asking Azure, and then each, or those named, for its clusters, side by side.
func aksList(ask ask, _ Access, want []string) (Listing, error) {
	var subs []struct {
		ID     string `json:"id"`
		Name   string `json:"name"`
		Tenant string `json:"tenantId"`
	}
	// With its warnings, for the one of azPartial.
	err := ask(&subs, []string{"az", "account", "list", "--output=json"})
	leftOut := errors.Is(err, errLeftOut)
	if err != nil && !leftOut {
		return Listing{}, err
	}
	var places []place
	times := map[string]int{}
	for _, s := range subs {
		// A sign-in without a subscription is listed under its tenant's id.
		if id := strings.ToLower(s.ID); id != strings.ToLower(s.Tenant) && subscription.MatchString(id) {
			places = append(places, place{name: s.Name, id: id, home: id})
			times[s.Name]++
		}
	}
	switch {
	case len(places) == 0 && leftOut:
		return Listing{}, &Failure{Tool: "az", Text: "it has no subscription that is enabled: az account list --all shows the others"}
	case len(places) == 0:
		return Listing{}, &Failure{Tool: "az", Text: "it is signed in to no subscription", Advice: azSignIn}
	}
	if len(want) > 0 {
		all := places
		places = nil
		for _, w := range want {
			known := false
			for _, p := range all {
				if strings.EqualFold(p.id, w) || strings.EqualFold(p.name, w) {
					known = true
					if !slices.Contains(places, p) {
						places = append(places, p)
					}
				}
			}
			if !known {
				return Listing{}, fmt.Errorf("az has no enabled subscription %s: az account list --all shows them all", oneLine(w))
			}
		}
	}
	for i, p := range places {
		if times[p.name] > 1 {
			places[i].name += " (" + p.id[:8] + ")"
		}
	}
	l := gather(places, func(p place) ([]Cluster, error) { return aksIn(ask, p.id) })
	if leftOut && len(want) == 0 {
		l.Notes = append(l.Notes, errLeftOut.Error())
	}
	return l, nil
}

// aksIn lists the clusters of a subscription, by the list of its resources that
// Azure keeps. az aks list would ask the service that runs the clusters, and where
// a subscription has never used that, az has it registered there, unasked.
func aksIn(ask ask, sub string) ([]Cluster, error) {
	var ans []struct {
		ID       string `json:"id"`
		Name     string `json:"name"`
		Location string `json:"location"`
		State    string `json:"provisioningState"`
	}
	if err := ask(&ans, azJSON("resource", "list", "--resource-type=Microsoft.ContainerService/managedClusters", "--subscription="+sub)); err != nil {
		return nil, err
	}
	if ans == nil {
		return nil, &Failure{Tool: "az", Text: "its answer holds no list of clusters"}
	}
	var found []Cluster
	var odd error
	for _, x := range ans {
		r, ok := aksParse(x.ID)
		state := strings.ToLower(x.State)
		x.Location = strings.ToLower(strings.ReplaceAll(x.Location, " ", "")) // East US is eastus
		switch {
		case !ok || r.scope != sub || !ValidRegion(x.Location):
			odd = fmt.Errorf("a cluster has an id or a location kcx does not know the form of: %s", oneLine(x.ID+" "+x.Location))
		case state != "deleting":
			found = append(found, Cluster{ID: r.ID, Name: x.Name, Region: x.Location, State: state})
		}
	}
	return found, odd
}

// aksGet describes one cluster, once its subscription lists it: that has the name
// as Azure writes it, and asks nothing of a service the subscription never used.
func aksGet(ask ask, _ Access, r Ref) (Cluster, error) {
	list, err := aksIn(ask, r.scope)
	i := slices.IndexFunc(list, func(c Cluster) bool { return c.ID == r.ID })
	if i < 0 {
		if err == nil {
			err = &Failure{Tool: "az", Text: "it lists no such cluster, or none that this sign-in may read"}
		}
		return Cluster{}, err
	}
	var ans struct {
		State string `json:"provisioningState"`
		Power struct {
			Code string `json:"code"`
		} `json:"powerState"`
		Access struct {
			Private bool `json:"enablePrivateCluster"`
		} `json:"apiServerAccessProfile"`
	}
	if err := ask(&ans, azJSON("aks", "show", "--name="+r.name, "--resource-group="+r.group, "--subscription="+r.scope)); err != nil {
		return Cluster{}, err
	}
	c := list[i]
	c.State = strings.ToLower(ans.State)
	c.Ready = slices.Contains([]string{"succeeded", "updating", "upgrading", "scaling"}, c.State)
	if strings.EqualFold(ans.Power.Code, "Stopped") {
		c.State, c.Ready = "stopped", false
	}
	c.Inside = ans.Access.Private
	return c, nil
}

// aksWarning is about a cluster that takes sign-ins of Entra ID: kubectl gets a
// token through kubelogin, and az has that use az's own sign-in, if it can.
func aksWarning(args []string, found bool) string {
	switch {
	case !found:
		return "kubectl signs in to it with kubelogin, which is not on PATH: " + azKubelogin
	case slices.Contains(args, "devicecode"):
		return "kubectl will ask for a code in the browser, since az did not have kubelogin use its own sign-in: update az, or " + azKubelogin
	}
	return ""
}

var (
	azError = regexp.MustCompile(`^\((\w+)\) (.+)$`)
	// azURL is a part of a message that differs from one subscription to the next.
	azURL      = regexp.MustCompile(` with url: \S+`)
	azUnsigned = regexp.MustCompile(`^(ExpiredAuthenticationToken|InvalidAuthenticationToken\w*|AuthenticationFailed)$`)
)

// azMessage finds az's message in what a failed run wrote: the first line that
// begins with ERROR and says something, else the last. A code in brackets comes
// first where a service said no. For a sign-in that is over az prints the command
// that renews it on a line of its own.
func azMessage(output []byte) (text, advice string) {
	last := ""
	for line := range strings.Lines(string(output)) {
		if line = strings.TrimSpace(line); line == "" {
			continue
		}
		last = line
		rest, marked := strings.CutPrefix(line, "ERROR: ")
		if marked && text == "" && !strings.HasPrefix(rest, "The command failed with an unexpected error") {
			text = rest
		}
		if strings.HasPrefix(line, "az login") {
			advice = "sign in with " + oneLine(line)
		}
	}
	if text == "" {
		text = last
	}
	text, _, _ = strings.Cut(azURL.ReplaceAllString(text, ""), " Trace ID: ")
	text, code := strings.TrimSuffix(text, "."), ""
	if m := azError.FindStringSubmatch(text); m != nil {
		code, text = m[1], m[2]+" ("+m[1]+")"
	}
	if advice == "" && (azUnsigned.MatchString(code) || strings.HasPrefix(text, "AADSTS")) {
		advice = azSignIn
	}
	return text, advice
}
