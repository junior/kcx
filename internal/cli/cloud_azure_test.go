package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const (
	subOne = "11111111-0000-0000-0000-000000000001"
	subTwo = "22222222-0000-0000-0000-000000000002"
)

// armID is a cluster's id as kcx keeps it.
func armID(sub, group, name string) string {
	return "/subscriptions/" + sub + "/resourceGroups/" + group + "/providers/Microsoft.ContainerService/managedClusters/" + name
}

// azLines answers for a sign-in with subscriptions Pay-As-You-Go and Dev, and
// the clusters in each as "GROUP/NAME" or "GROUP/NAME STATE", with Azure's own
// spelling; one named inner is private.
func azLines(t *testing.T, one, two []string) *toolLines {
	l := &toolLines{t: t, answers: map[string]string{
		"az account list --only-show-errors --output=json": `[{"id": "` + subOne + `", "name": "Pay-As-You-Go", "tenantId": "t"}, {"id": "` + subTwo + `", "name": "Dev", "tenantId": "t"}]`,
	}}
	for sub, clusters := range map[string][]string{subOne: one, subTwo: two} {
		list := []map[string]string{}
		for _, c := range clusters {
			where, state, _ := strings.Cut(c, " ")
			group, name, _ := strings.Cut(where, "/")
			power, prov := "Running", state
			switch state {
			case "":
				prov = "Succeeded"
			case "Stopped": // the list does not tell
				power, prov = "Stopped", "Succeeded"
			}
			list = append(list, map[string]string{"id": strings.Replace(armID(sub, group, name), "resourceGroups", "resourcegroups", 1), "name": name, "location": "eastus", "provisioningState": prov})
			l.answers["az aks show --name="+strings.ToLower(name)+" --resource-group="+strings.ToLower(group)+" --subscription="+sub+" --only-show-errors --output=json"] =
				`{"provisioningState": "` + prov + `", "powerState": {"code": "` + power + `"}, "apiServerAccessProfile": {"enablePrivateCluster": ` + map[bool]string{true: "true", false: "null"}[name == "inner"] + `}}`
		}
		b, _ := json.Marshal(list)
		l.answers["az resource list --resource-type=Microsoft.ContainerService/managedClusters --subscription="+sub+" --only-show-errors --output=json"] = string(b)
	}
	return l
}

// kcx cloud azure: the clusters of every subscription, those of one name told
// apart by their resource group, and by the subscription too where two groups have
// the same name.
func TestCloudAzure(t *testing.T) {
	e, l := cloudFixture(t)
	f := azLines(t, []string{"Web-RG/aks", "prod/aks", "prod/Shop", "prod/inner Creating"}, []string{"prod/aks", "lab/old Stopped", "lab/going Deleting"})
	r := kcxCloud(f.run, e, l, noTerminal, "azure")
	row := func(name, state, sub, group, cloud string) string {
		return name + "|eastus|" + state + "|-|" + armID(sub, group, strings.ToLower(cloud)) + "|" + cloud
	}
	want := []string{"NAME|REGION|STATE|IN-KCX|ID|CLOUD-NAME",
		row("Shop", "succeeded", subOne, "prod", "Shop"),
		row("aks-prod-11111111", "succeeded", subOne, "prod", "aks"),
		row("aks-web-rg-11111111", "succeeded", subOne, "web-rg", "aks"),
		row("inner", "creating", subOne, "prod", "inner"),
		row("aks-prod-22222222", "succeeded", subTwo, "prod", "aks"),
		row("old", "succeeded", subTwo, "lab", "old"),
	}
	var got []string
	for line := range strings.Lines(r.out) {
		got = append(got, strings.Join(strings.Fields(line), "|"))
	}
	if r.err != "" || strings.Join(got, "\n") != strings.Join(want, "\n") || !strings.HasPrefix(r.errs, "kcx: asking Azure for its clusters\nkcx: nothing was added") {
		t.Fatalf("%+v\nwant\n%s", r, strings.Join(want, "\n"))
	}

	r = kcxCloud(f.run, e, l, noTerminal, "azure", "Shop", "inner", "old", "--readonly")
	path := filepath.Join(l.Profiles, "cloud.toml")
	if want := "kcx: added Shop, inner, old to " + path + "\nkcx: inner has no public endpoint: it answers only from inside its network\nkcx: inner may not be ready: Azure calls it creating\n" +
		"kcx: old may not be ready: Azure calls it stopped\nkcx: kcx NAME switches to one of them, and fetches it the first time\n"; r.err != "" || r.out != want {
		t.Errorf("%+v\nwant\n%s", r, want)
	}
	if got := readTestFile(t, path); !strings.HasPrefix(got, cloudHead+`
[provider.azure]
kind = "aks"

[group.azure]
label    = "Azure (AKS)"
color    = "blue"
provider = "azure"

[cluster.Shop]
group    = "azure"
site     = "eastus"
id       = "`+armID(subOne, "prod", "shop")+`"
readonly = true
`) {
		t.Errorf("cloud.toml:\n%s", got)
	}

	// An id counts in any spelling, and one subscription says nothing of another's.
	f = azLines(t, []string{"prod/aks"}, []string{"lab/old"})
	r = kcxCloud(f.run, e, l, noTerminal, "aks", strings.ToUpper(armID(subOne, "prod", "shop")))
	if r.err != "" || !strings.HasPrefix(r.errs, "kcx: in kcx already: Shop (") || len(f.asked) != 0 {
		t.Errorf("%+v, asked %q", r, f.asked)
	}
	r = kcxCloud(f.run, e, l, noTerminal, "azure")
	if r.err != "" || strings.Count(r.errs, "Azure does not list") != 2 || strings.Contains(r.errs, "does not list old") {
		t.Errorf("%+v", r)
	}
	f = azLines(t, []string{"prod/aks"}, nil)
	r = kcxCloud(f.run, e, l, noTerminal, "azure", "--subscription", "dev")
	if r.err != "" || r.out != "" || !strings.HasSuffix(r.errs, "kcx: Azure lists no cluster in Dev; for one whose id you have: kcx cloud azure ID\n") || len(f.asked) != 2 {
		t.Errorf("%+v, asked %q", r, f.asked)
	}
}

// What another cloud takes is refused before anything runs, and so is what is
// not a subscription or a cluster.
func TestCloudAzureRefuses(t *testing.T) {
	e, l := cloudFixture(t)
	f := azLines(t, nil, nil)
	for arg, want := range map[string]string{
		"--region=eastus":          "usage: Azure has no --region: kcx cloud azure takes --all, --subscription, --readonly, --dry-run",
		"--account=work":           "usage: Azure has no --account: kcx cloud azure takes --all, --subscription, --readonly, --dry-run",
		"--subscription":           "usage: --subscription needs a value",
		"--subscription=--all":     "usage: --subscription takes one subscription, such as Pay-As-You-Go, and can be given again; not --all",
		"/subscriptions/" + subOne: "usage: /subscriptions/" + subOne + " is not the id of a cluster in Azure (/subscriptions/ID/resourceGroups/GROUP/providers/Microsoft.ContainerService/managedClusters/NAME)",
	} {
		if r := kcxCloud(f.run, e, l, noTerminal, "azure", arg); r.err != want || len(f.asked) != 0 {
			t.Errorf("%s: %+v, asked %q", arg, r, f.asked)
		}
	}
	if r := kcxCloud(f.run, e, l, noTerminal, "azure", "--subscription=nosuch"); r.err != "az knows no subscription nosuch: az account list shows those it does" {
		t.Errorf("%+v", r)
	}
}

// az writes a kubeconfig that kubectl can use only with another program. What az
// says about that is not shown, so kcx says it.
func TestCloudAzureFetch(t *testing.T) {
	needsPOSIX(t)
	e, l := cloudFixture(t)
	if r := kcxCloud(azLines(t, []string{"Web-RG/Shop"}, nil).run, e, l, noTerminal, "azure", "Shop"); r.err != "" {
		t.Fatalf("%+v", r)
	}
	bin := t.TempDir()
	kube, err := filepath.Abs(filepath.Join("..", "cloud", "testdata", "aks-devicecode.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	script := "#!/bin/sh\nfor a in \"$@\"; do case \"$a\" in --file=*) cat '" + kube + "' >\"${a#*=}\" ;; esac; done\n"
	if err := os.WriteFile(filepath.Join(bin, "az"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	code, out, errs := runKcx(t, e, "fetch", "Shop")
	if code != 0 || !strings.HasPrefix(out, "kcx: fetched Shop ("+l.PermFile("Shop")+")\n") || errs != "kcx: fetching Shop (Azure, resource group web-rg)\n"+
		"kcx: Shop: kubectl signs in to it with kubelogin, which is not on PATH: install Azure's kubelogin (github.com/Azure/kubelogin; Homebrew's kubelogin is another program); then kcx fetch Shop\n" {
		t.Errorf("%d %q %q", code, out, errs)
	}
}

// What the cloud calls a cluster is made to fit, and so is what tells it from
// others of its name: of a long one, the end.
func TestFitName(t *testing.T) {
	g, n := strings.Repeat("g", 50), strings.Repeat("n", 60)
	for _, c := range []struct{ name, suffix, want string }{
		{"web", "", "web"},
		{"Web 1", "prod", "Web-1-prod"},
		{" (web) ", "a_(1)", "web-a_-1"},
		{"", "", "cluster"},
		{"--", "x", "cluster-x"},
		{"aks", g, "aks-" + g[:40]},
		{"aks", "gggggggggg-" + g[:39], "aks-" + g[:39]},
		{n, g, n[:22] + "-" + g[:40]},
		{n + "nnnn", "", n + "nnn"},
		{n + "nn-x", "", n + "nn"},
	} {
		if got := fitName(c.name, c.suffix); got != c.want {
			t.Errorf("fitName(%q, %q) = %q, want %q", c.name, c.suffix, got, c.want)
		}
	}
}
