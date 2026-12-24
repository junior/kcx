package cloud

import (
	"context"
	"errors"
	"os/user"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// The aks files in testdata are what az 2.94.1 printed to these commands, in
// answer to a stand-in for Azure's API, or wrote: every value is made up. The
// traceback in aks-network.txt is cut short.

const (
	payg     = "11111111-0000-0000-0000-000000000001"
	shop     = "/subscriptions/" + payg + "/resourceGroups/web-rg/providers/Microsoft.ContainerService/managedClusters/shop"
	accounts = "az account list --output=json"
	leftOut  = "WARNING: A few accounts are skipped as they don't have 'Enabled' state. Use '--all' to display them.\n"
)

// inSub is the command that lists a subscription's clusters.
func inSub(id string) string {
	return "az resource list --resource-type=Microsoft.ContainerService/managedClusters --subscription=" + id + " --only-show-errors --output=json"
}

func aksShow(name, group string) string {
	return "az aks show --name=" + name + " --resource-group=" + group + " --subscription=" + payg + " --only-show-errors --output=json"
}

// Azure pays no regard to case and writes one id in several, so kcx keeps one
// spelling of it.
func TestAKSParse(t *testing.T) {
	arm := func(sub, group, name string) string {
		return "/subscriptions/" + sub + "/resourceGroups/" + group + "/providers/Microsoft.ContainerService/managedClusters/" + name
	}
	for id, want := range map[string]string{
		shop:                                      shop,
		arm(payg, "Web-RG", "Shop"):               shop,
		strings.ToUpper(shop):                     shop,
		strings.TrimPrefix(shop, "/"):             shop,
		shop + "/":                                shop,
		arm(payg, "-a_(1).b", "x"):                arm(payg, "-a_(1).b", "x"),
		arm(payg, "Gr\u00f6\u00dfe", "x"):         arm(payg, "gr\u00f6\u00dfe", "x"),
		arm(payg, strings.Repeat("g", 90), "x"):   arm(payg, strings.Repeat("g", 90), "x"),
		arm(payg, strings.Repeat("g", 91), "x"):   "",
		arm(payg, "g", strings.Repeat("n", 63)):   arm(payg, "g", strings.Repeat("n", 63)),
		arm(payg, "g", strings.Repeat("n", 64)):   "",
		arm(payg, "..", "x"):                      "",
		arm(payg, "g h", "x"):                     "",
		arm(payg, "g&calc", "x"):                  "",
		arm(payg, "g", "-x"):                      "",
		arm(payg, "g", "x-"):                      "",
		arm(payg, "g", "x --debug"):               "",
		arm(payg, "g", "x\n"):                     "",
		arm(payg, "g", ""):                        "",
		arm("1111", "g", "x"):                     "",
		arm(strings.Repeat("-", 36), "g", "x"):    "",
		"/subscriptions/" + payg:                  "",
		arm(payg, "g", "x") + "/agentPools/p":     "",
		strings.Replace(shop, "Service", "s/", 1): "",
		"https://management.azure.com" + shop:     "",
		"Pay-As-You-Go":                           "",
	} {
		r, ok := aks.Parse(id)
		if r.ID != want || ok != (want != "") {
			t.Errorf("Parse(%q) = %q, %v; want %q", id, r.ID, ok, want)
		}
	}
	if r, _ := aks.Parse(shop); r.Where != "resource group web-rg" || strings.Join(r.Tags, " ") != "web-rg web-rg-11111111" || r.home != payg {
		t.Errorf("%+v", r)
	}
}

func TestAKSFetchArgs(t *testing.T) {
	want := "az aks get-credentials --name=shop --resource-group=web-rg --subscription=" + payg + " --file=/tmp/out --only-show-errors"
	if got := strings.Join(aks.FetchArgs(Access{}, shop, "", "/tmp/out"), " "); got != want {
		t.Errorf("%s\nwant\n%s", got, want)
	}
}

// Every subscription az is signed in to, by the resources Azure lists for it: the
// clusters keep the name Azure has for them, and one on its way out is left out.
func TestAKSList(t *testing.T) {
	o := &lines{t: t, answers: map[string]any{
		accounts:    partly{testdata(t, "aks-accounts.json"), leftOut},
		inSub(payg): testdata(t, "aks-list.json"),
		inSub("22222222-0000-0000-0000-000000000002"): `[{"id": "` + strings.ReplaceAll(shop, payg, "22222222-0000-0000-0000-000000000002") + `", "name": "shop", "location": "westeurope", "provisioningState": "Deleting"}]`,
		inSub("44444444-0000-0000-0000-000000000004"): failed(testdata(t, "aks-denied.txt")),
		inSub("55555555-0000-0000-0000-000000000005"): testdata(t, "aks-list-none.json"),
	}}
	l, err := aks.List(context.Background(), o.run, Access{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	arm := func(group, name string) string {
		return strings.NewReplacer("web-rg", group, "shop", name).Replace(shop)
	}
	if want := []Cluster{{ID: shop, Name: "Shop", Region: "eastus", State: "succeeded"}, {ID: arm("rg_dev", "dev"), Name: "dev", Region: "eastus", State: "succeeded"},
		{ID: arm("rg_priv", "inside"), Name: "inside", Region: "westeurope", State: "succeeded"}}; !slices.Equal(l.Clusters, want) {
		t.Errorf("clusters: %+v\nwant %+v", l.Clusters, want)
	}
	if got := strings.Join(l.Places, ", "); got != "Pay as you go, Lab (2), No rights, Fresh" {
		t.Errorf("subscriptions: %s", got)
	}
	if want := []string{"az leaves out subscriptions that are not enabled: az account list --all shows them"}; !slices.Equal(l.Notes, want) {
		t.Errorf("notes: %q", l.Notes)
	}
	if len(l.Missed) != 1 || l.Missed[0].Place != "No rights" || !strings.HasPrefix(l.Missed[0].Err.Error(), "az: The client 'x' with object id 'y' does not have authorization") {
		t.Errorf("missed: %v", l.Missed)
	}
	for id, want := range map[string]bool{shop: true, strings.Replace(shop, "1111", "4444", 1): false, strings.Replace(shop, payg, "44444444-0000-0000-0000-000000000004", 1): false} {
		if r, _ := aks.Parse(id); l.Covers(r) != want {
			t.Errorf("Covers(%s) = %v", id, !want)
		}
	}
}

// A subscription is named as az account list has it, or by its id; two may have
// the same name.
func TestAKSListNamed(t *testing.T) {
	two, three := strings.ReplaceAll(payg, "1", "2"), strings.ReplaceAll(payg, "1", "3")
	list := `[{"id": "` + strings.ToUpper(payg) + `", "name": "Pay-As-You-Go", "tenantId": "t"}, {"id": "` + two + `", "name": "Dev", "tenantId": "t"}, {"id": "` + three + `", "name": "Dev", "tenantId": "t"},
		{"id": "99999999-0000-0000-0000-000000000009", "name": "N/A(tenant level account)", "tenantId": "99999999-0000-0000-0000-000000000009"}, {"id": "--debug", "name": "Odd", "tenantId": "t"}]`
	for _, c := range []struct {
		want           []string
		places, failed string
	}{
		{nil, "Pay-As-You-Go, Dev (22222222), Dev (33333333)", ""},
		{[]string{"pay-as-you-go"}, "Pay-As-You-Go", ""},
		{[]string{three, "dev"}, "Dev (33333333), Dev (22222222)", ""},
		{[]string{strings.ToUpper(two), "Pay-As-You-Go", "PAY-AS-YOU-GO"}, "Dev (22222222), Pay-As-You-Go", ""},
		{[]string{"Dev", "nosuch"}, "", "az has no enabled subscription nosuch: az account list --all shows them all"},
		{[]string{"N/A(tenant level account)"}, "", "az has no enabled subscription N/A(tenant level account): az account list --all shows them all"},
	} {
		// Others are left out, which matters where none is named.
		o := &lines{t: t, answers: map[string]any{accounts: partly{list, leftOut}, inSub(payg): "[]", inSub(two): "[]", inSub(three): "[]"}}
		l, err := aks.List(context.Background(), o.run, Access{}, c.want)
		if strings.Join(l.Places, ", ") != c.places || errText(err) != c.failed || len(l.Missed) != 0 || len(l.Notes) == 1 != (c.want == nil) || len(o.asked) != 1+len(l.Places) {
			t.Errorf("%q: %q, %v, %v, notes %q, asked %q", c.want, l.Places, l.Missed, err, l.Notes, o.asked)
		}
	}
}

// Azure writes a location as a word, or as a person does.
func TestAKSLocation(t *testing.T) {
	for location, want := range map[string]string{"eastus": "eastus", "East US": "eastus", "West Europe": "westeurope", "eastus2euap": "eastus2euap"} {
		o := &lines{t: t, answers: map[string]any{accounts: `[{"id": "` + payg + `", "name": "x"}]`, inSub(payg): `[{"id": "` + shop + `", "name": "shop", "location": "` + location + `", "provisioningState": "Succeeded"}]`}}
		if l, err := aks.List(context.Background(), o.run, Access{}, nil); err != nil || len(l.Clusters) != 1 || l.Clusters[0].Region != want {
			t.Errorf("%s: %+v, %v", location, l, err)
		}
	}
}

// az keeps its memory of a directory for each person, by the name that Python
// finds, and kcx switches it off for whoever runs it.
func TestAZUser(t *testing.T) {
	vars := map[string]string{"LOGNAME": "one", "USER": "two", "LNAME": "three", "USERNAME": "four"}
	getenv := func(k string) string { return vars[k] }
	for _, k := range []string{"LOGNAME", "USER", "LNAME", "USERNAME"} {
		if got := azUser(getenv); got != vars[k] {
			t.Errorf("%q, want %q, of %s", got, vars[k], k)
		}
		delete(vars, k)
	}
	if u, err := user.Current(); err == nil && azUser(getenv) != u.Username {
		t.Errorf("%q, want %q", azUser(getenv), u.Username)
	}
}

func TestAKSSubscription(t *testing.T) {
	for s, want := range map[string]bool{"Pay-As-You-Go": true, "Caf\u00e9 (2) & co": true, payg: true, "--debug": false, "a\x1b[31m": false, "a\nb": false} {
		if aks.ValidPlace(s) != want {
			t.Errorf("%q: %v", s, !want)
		}
	}
}

// A sign-in that is over fails in every subscription, and is said once.
func TestAKSListThatFails(t *testing.T) {
	const one, two = "44444444-0000-0000-0000-000000000004", "55555555-0000-0000-0000-000000000005"
	over := failed(testdata(t, "aks-signed-out.txt"))
	list := `[{"id": "` + one + `", "name": "One"}, {"id": "` + two + `", "name": "Two"}]`
	for name, c := range map[string]struct {
		answers map[string]any
		missed  int
		want    string
	}{
		"signed out":            {map[string]any{accounts: testdata(t, "aks-accounts-none.json")}, 0, "az: it is signed in to no subscription; sign in with az login"},
		"no subscription":       {map[string]any{accounts: `[{"id": "` + one + `", "name": "N/A(tenant level account)", "tenantId": "` + one + `"}]`}, 0, "az: it is signed in to no subscription; sign in with az login"},
		"none that is enabled":  {map[string]any{accounts: partly{"[]", leftOut}}, 0, "az: it has no subscription that is enabled: az account list --all shows the others"},
		"over in all of them":   {map[string]any{accounts: list, inSub(one): over, inSub(two): over}, 0, "az: AADSTS700082: The refresh token has expired due to inactivity. The token was issued on 2026-09-01T10:00:00.0000000Z and was inactive for 90.00:00:00; sign in with az login"},
		"over in one of them":   {map[string]any{accounts: list, inSub(one): over, inSub(two): "[]"}, 1, ""},
		"no rights in any":      {map[string]any{accounts: list, inSub(one): failed(testdata(t, "aks-denied.txt")), inSub(two): failed(testdata(t, "aks-denied.txt"))}, 2, ""},
		"az is broken":          {map[string]any{accounts: failed("ERROR: The command failed with an unexpected error. Here is the traceback:\nERROR: [Errno 13] Permission denied: '/x'\n")}, 0, "az: [Errno 13] Permission denied: '/x'"},
		"no list":               {map[string]any{accounts: list, inSub(one): "null", inSub(two): "[]"}, 1, ""},
		"an odd location":       {map[string]any{accounts: list, inSub(one): `[{"id": "` + strings.Replace(shop, payg, one, 1) + `", "name": "x", "location": "east/us"}]`, inSub(two): "[]"}, 1, ""},
		"an id of another form": {map[string]any{accounts: list, inSub(one): `[{"id": "/x", "name": "x", "location": "eastus"}]`, inSub(two): "[]"}, 1, ""},
		"another's cluster":     {map[string]any{accounts: list, inSub(one): `[{"id": "` + shop + `", "name": "x", "location": "eastus"}]`, inSub(two): "[]"}, 1, ""},
	} {
		o := &lines{t: t, answers: c.answers}
		if l, err := aks.List(context.Background(), o.run, Access{}, nil); errText(err) != c.want || len(l.Missed) != c.missed || len(l.Clusters) != 0 {
			t.Errorf("%s: %+v, %v; want %s", name, l, err, c.want)
		}
	}
}

func TestAKSGet(t *testing.T) {
	as := func(old, new string) string {
		all := testdata(t, "aks-get.json")
		if !strings.Contains(all, old) {
			t.Fatalf("no %s in the answer", old)
		}
		return strings.ReplaceAll(all, old, new)
	}
	web := Cluster{ID: shop, Name: "Shop", Region: "eastus", State: "succeeded", Ready: true}
	with := func(f func(c *Cluster)) Cluster { c := web; f(&c); return c }
	for name, c := range map[string]struct {
		list, answer any
		want         Cluster
		err          string
	}{
		"as the tool prints it": {nil, as("Shop", "Shop"), web, ""},
		"private":               {nil, as(`"enablePrivateCluster": false`, `"enablePrivateCluster": true`), with(func(c *Cluster) { c.Inside = true }), ""},
		"stopped":               {nil, as(`"code": "Running"`, `"code": "Stopped"`), with(func(c *Cluster) { c.State, c.Ready = "stopped", false }), ""},
		"upgrading":             {nil, as(`"provisioningState": "Succeeded"`, `"provisioningState": "Upgrading"`), with(func(c *Cluster) { c.State = "upgrading" }), ""},
		"being changed":         {nil, as(`"provisioningState": "Succeeded"`, `"provisioningState": "Updating"`), with(func(c *Cluster) { c.State = "updating" }), ""},
		"getting more nodes":    {nil, as(`"provisioningState": "Succeeded"`, `"provisioningState": "Scaling"`), with(func(c *Cluster) { c.State = "scaling" }), ""},
		"still being created":   {nil, as(`"provisioningState": "Succeeded"`, `"provisioningState": "Creating"`), with(func(c *Cluster) { c.State, c.Ready = "creating", false }), ""},
		"not listed":            {"[]", nil, Cluster{}, "az: it lists no such cluster, or none that this sign-in may read"},
		"no answer":             {failed(testdata(t, "aks-expired.txt")), nil, Cluster{}, "az: The access token expiry UTC time '12/23/2026 1:00:00 PM' is earlier than current UTC time '12/23/2026 6:00:00 PM' (ExpiredAuthenticationToken); sign in with az login"},
		"gone a moment later":   {nil, failed(testdata(t, "aks-nosuch.txt")), Cluster{}, "az: The Resource 'Microsoft.ContainerService/managedClusters/nosuch' under resource group 'web-rg' was not found. For more details please go to https://aka.ms/ARMResourceNotFoundFix (ResourceNotFound)"},
	} {
		if c.list == nil {
			c.list = testdata(t, "aks-list.json")
		}
		o := &lines{t: t, answers: map[string]any{inSub(payg): c.list, aksShow("shop", "web-rg"): c.answer}}
		got, errs := aks.Get(context.Background(), o.run, Access{}, []string{shop})
		if got[0] != c.want || errText(errs[0]) != c.err {
			t.Errorf("%s: %+v, %v; want %+v, %s", name, got[0], errs[0], c.want, c.err)
		}
	}
}

func TestAKSWarning(t *testing.T) {
	found := func(string) (string, error) { return "/x", nil }
	none := func(string) (string, error) { return "", errors.New("not found") }
	for _, c := range []struct {
		file   string
		look   func(string) (string, error)
		begins string
	}{
		{"aks-kubeconfig.yaml", found, ""},
		{"aks-kubeconfig.yaml", none, "kubectl signs in to it with kubelogin, which is not on PATH: install Azure's kubelogin"},
		{"aks-devicecode.yaml", none, "kubectl signs in to it with kubelogin, which is not on PATH: install Azure's kubelogin"},
		{"aks-devicecode.yaml", found, "kubectl will ask for a code in the browser, since az did not have kubelogin use its own sign-in: update az, or install"},
		{"nosuch.yaml", none, ""},
	} {
		if got := aks.Warning(filepath.Join("testdata", c.file), c.look); !strings.HasPrefix(got, c.begins) || (got == "") != (c.begins == "") {
			t.Errorf("%s: %q", c.file, got)
		}
	}
	if got := eks.Warning(filepath.Join("testdata", "eks-kubeconfig.yaml"), none); got != "" {
		t.Errorf("a cloud without such a program: %q", got)
	}
}

func TestAZMessage(t *testing.T) {
	for _, c := range []struct{ file, want, advice string }{
		{"aks-signed-out.txt", "AADSTS700082: The refresh token has expired due to inactivity. The token was issued on 2026-09-01T10:00:00.0000000Z and was inactive for 90.00:00:00", azSignIn},
		{"aks-expired.txt", "The access token expiry UTC time '12/23/2026 1:00:00 PM' is earlier than current UTC time '12/23/2026 6:00:00 PM' (ExpiredAuthenticationToken)", azSignIn},
		{"aks-no-login.txt", "Please run 'az login' to setup account", ""}, // says what to do
		{"aks-network.txt", `HTTPSConnectionPool(host='127.0.0.1', port=54276): Max retries exceeded (Caused by NewConnectionError("HTTPSConnection(host='127.0.0.1', port=54276): Failed to establish a new connection: [Errno 61] Connection refused"))`, ""},
	} {
		if text, advice := azMessage([]byte(testdata(t, c.file))); text != c.want || advice != c.advice {
			t.Errorf("%s: %q, %q; want %q, %q", c.file, text, advice, c.want, c.advice)
		}
	}
	for out, want := range map[string]string{
		"":                           "az: failed (exit status 1)",
		"ERROR: One.\nERROR: Two.\n": "az: One",
		"ERROR: AADSTS700003: Device object was not found in the tenant. Trace ID: 0\n":                                            "az: AADSTS700003: Device object was not found in the tenant; sign in with az login",
		"Traceback (most recent call last):\n  File \"x\"\nconfigparser.DuplicateSectionError: section 'core' already exists\n":    "az: configparser.DuplicateSectionError: section 'core' already exists",
		"/x.py:119: SyntaxWarning: \"\\/\" is an invalid escape sequence.\r\n  y\r\nERROR: (Forbidden) No.\r\nCode: Forbidden\r\n": "az: No (Forbidden)",
		"ERROR: AADSTS50076: Due to a configuration change you must use multi-factor authentication. Trace ID: 0 Timestamp: 1\nRun the command below to authenticate interactively:\naz logout\naz login --tenant \"t\" --scope \"https://management.core.windows.net//.default\"\n": `az: AADSTS50076: Due to a configuration change you must use multi-factor authentication; sign in with az login --tenant "t" --scope "https://management.core.windows.net//.default"`,
	} {
		if got := aks.Failed([]byte(out), errors.New("exit status 1")).Error(); got != want {
			t.Errorf("%q: %q, want %q", out, got, want)
		}
	}
}
