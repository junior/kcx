package profile

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const acme = `
[provider.acme]
command  = ["acme", "get-kubeconfig", "{host}", "-u", "{user}", "-c", "{out}"]
secret   = "acme-secret"
host     = "{name}.k8s.acme.example"
user     = ["{env.ACME_USER}", "svc-{env.USER}"]
rejected = "401|access_denied"
timeout  = "90s"

[group.production]
label    = "Production"
provider = "acme"
color    = "red"
readonly = true

[group.lab]
provider = "acme"

[cluster.prod1]
group   = "production"
site    = "austin"
aliases = ["main"]

[cluster.office2-lab]
group = "lab"
site  = "bastrop"

[cluster.odd-one]
group    = "lab"
host     = "k8s.odd.acme.example"
readonly = true
`

func writeProfile(t *testing.T, dir, name, content string) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestFilesAndLoad(t *testing.T) {
	dir := t.TempDir()
	writeProfile(t, dir, "b.toml", acme)
	writeProfile(t, dir, "a.toml", "[provider.other]\ncommand = [\"true\"]\n[group.g]\nprovider = \"other\"\n[cluster.z]\ngroup = \"g\"\n")
	writeProfile(t, dir, ".hidden.toml", "[cluster.hidden]\n")
	writeProfile(t, dir, "notes.txt", "x")
	files, err := Files([]string{dir, filepath.Join(dir, "missing")})
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 2 || !strings.HasSuffix(files[0], "a.toml") || !strings.HasSuffix(files[1], "b.toml") {
		t.Fatalf("files: %v", files)
	}
	set, err := Load(files)
	if err != nil {
		t.Fatal(err)
	}
	// Names and groups come file by file, in the order written, not sorted.
	if strings.Join(set.Names(), ",") != "z,prod1,office2-lab,odd-one" {
		t.Fatalf("names: %v", set.Names())
	}
	if strings.Join(set.GroupNames(), ",") != "g,production,lab" {
		t.Fatalf("groups: %v", set.GroupNames())
	}
	if set.Groups["production"].Display() != "Production" || set.Groups["lab"].Display() != "lab" {
		t.Fatal("a group shows its label, or its name without one")
	}
	c, ok := set.Lookup("main")
	if !ok || c.Name != "prod1" {
		t.Fatal("alias lookup")
	}
	if !set.Readonly(c) {
		t.Fatal("prod1 inherits readonly from production")
	}
	if r, _ := set.Lookup("office2-lab"); set.Readonly(r) {
		t.Fatal("office2-lab is not read-only")
	}
	if o, _ := set.Lookup("odd-one"); !set.Readonly(o) {
		t.Fatal("odd-one sets readonly itself")
	}
	if strings.Join(set.InGroup("lab"), ",") != "office2-lab,odd-one" {
		t.Fatalf("InGroup: %v", set.InGroup("lab"))
	}
	p := set.ProviderOf(c)
	if p.Name != "acme" || p.Kind != "command" || p.RejectedRE() == nil || p.TimeoutDuration().Seconds() != 90 {
		t.Fatalf("provider: %+v", p)
	}
	if !p.RejectedRE().MatchString("HTTP 401 Unauthorized") {
		t.Fatal("rejected pattern")
	}
}

func TestResolveAndCommand(t *testing.T) {
	dir := t.TempDir()
	set, err := Load([]string{writeProfile(t, dir, "acme.toml", acme)})
	if err != nil {
		t.Fatal(err)
	}
	env := func(k string) string {
		return map[string]string{"USER": "jane"}[k]
	}
	c, _ := set.Lookup("prod1")
	host, user, err := set.Resolve(c, "", env)
	if err != nil || host != "prod1.k8s.acme.example" || user != "svc-jane" {
		t.Fatalf("resolve: %q %q %v", host, user, err)
	}
	envWith := func(k string) string {
		return map[string]string{"USER": "jane", "ACME_USER": "ops-jane"}[k]
	}
	_, user, _ = set.Resolve(c, "", envWith)
	if user != "ops-jane" {
		t.Fatalf("the first non-empty template wins: %q", user)
	}
	_, user, _ = set.Resolve(c, "someone", envWith)
	if user != "someone" {
		t.Fatalf("-u wins: %q", user)
	}
	odd, _ := set.Lookup("odd-one")
	host, _, _ = set.Resolve(odd, "", env)
	if host != "k8s.odd.acme.example" {
		t.Fatalf("the cluster's host wins over the provider's template: %q", host)
	}
	args, err := set.Command(c, host, "svc-jane", "/tmp/out", env)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(args, " ") != "acme get-kubeconfig k8s.odd.acme.example -u svc-jane -c /tmp/out" {
		t.Fatalf("command: %v", args)
	}
	if _, err := Render("{nope}", Vars{}); err == nil || !strings.Contains(err.Error(), "unknown placeholder {nope}") {
		t.Fatalf("unknown placeholder: %v", err)
	}
	if s, _ := Render("a{env.MISSING}b", Vars{Getenv: env}); s != "ab" {
		t.Fatalf("missing env renders empty: %q", s)
	}
}

const (
	ocid     = "ocid1.cluster.oc1.us-chicago-1.aaaamadeup"
	okeGroup = "[provider.o]\nkind = \"oke\"\n[group.g]\nprovider = \"o\"\n"
)

// A cluster in a cloud kcx knows is fetched by its id, through the cloud's own
// tool: the profile holds no command.
func TestCloudCluster(t *testing.T) {
	dir := t.TempDir()
	set, err := Load([]string{writeProfile(t, dir, "acme.toml", acme), writeProfile(t, dir, "cloud.toml", okeGroup+`
[provider.work]
kind    = "oke"
account = "work"
auth    = "security_token"
timeout = "30s"
[cluster.api]
group = "g"
site  = "Chicago, somewhere"
id    = "`+ocid+`"
[cluster.inner]
group    = "g"
provider = "work"
id       = "ocid1.cluster.oc1.iad.bbbbmadeup"
endpoint = "private"
[provider.aws]
kind    = "eks"
account = "work"
[cluster.shop]
group    = "g"
provider = "aws"
id       = "arn:aws:eks:us-west-2:111122223333:cluster/web"
[provider.azure]
kind = "aks"
[cluster.dev]
group    = "g"
provider = "azure"
id       = "/subscriptions/11111111-0000-0000-0000-000000000001/resourcegroups/Web-RG/providers/Microsoft.ContainerService/managedClusters/Dev"
[provider.google]
kind    = "gke"
account = "jane@example.com"
[cluster.front]
group    = "g"
provider = "google"
id       = "gke_shop-dev_us-central1_web"
endpoint = "private"
`)})
	if err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]string{
		"shop":  "aws eks update-kubeconfig --name=web --region=us-west-2 --kubeconfig=/tmp/out --profile=work",
		"front": "gcloud container clusters get-credentials web --location=us-central1 --project=shop-dev --account=jane@example.com --internal-ip",
		"dev":   "az aks get-credentials --name=dev --resource-group=web-rg --subscription=11111111-0000-0000-0000-000000000001 --file=/tmp/out --only-show-errors",
		"api":   "oci ce cluster create-kubeconfig --cluster-id " + ocid + " --region us-chicago-1 --file /tmp/out --token-version 2.0.0 --kube-endpoint PUBLIC_ENDPOINT --with-auth-context --max-retries 3",
		"inner": "oci ce cluster create-kubeconfig --cluster-id ocid1.cluster.oc1.iad.bbbbmadeup --region us-ashburn-1 --file /tmp/out --token-version 2.0.0 --kube-endpoint PRIVATE_ENDPOINT --with-auth-context --auth security_token --profile work --max-retries 3",
	} {
		c, _ := set.Lookup(name)
		host, user, err := set.Resolve(c, "", func(string) string { return "" })
		if err != nil || host != "" || user != "" {
			t.Errorf("%s: %q, %q, %v", name, host, user, err)
		}
		args, err := set.Command(c, host, user, "/tmp/out", nil)
		if got := strings.Join(args, " "); err != nil || got != want {
			t.Errorf("%s: %v\n%s\nwant\n%s", name, err, got, want)
		}
	}
	// An id counts in any of its spellings, and is kept in one.
	for name, want := range map[string]string{
		"dev":   "/subscriptions/11111111-0000-0000-0000-000000000001/resourceGroups/web-rg/providers/Microsoft.ContainerService/managedClusters/dev",
		"front": "projects/shop-dev/locations/us-central1/clusters/web",
	} {
		if c, _ := set.Lookup(name); c.ID != want {
			t.Errorf("%s: %s", name, c.ID)
		}
	}
	prod1, _ := set.Lookup("prod1")
	api, _ := set.Lookup("api")
	if set.ProviderOf(prod1).Cloud() != nil || set.ProviderOf(api).Cloud() == nil {
		t.Error("only the oke provider is a cloud's")
	}
}

// A command of the profile's own may name the cluster's id and its site; one
// that has none stops the fetch instead of leaving a hole in the command.
func TestIDAndSiteInACommand(t *testing.T) {
	set, err := Load([]string{writeProfile(t, t.TempDir(), "x.toml", `
[provider.x]
command = ["x", "--id", "{id}", "--region={site}", "{host}"]
host    = "{name}.{site}.example"
[group.g]
provider = "x"
[cluster.a]
group = "g"
id    = "any form: 42"
site  = "north-1"
[cluster.b]
group = "g"
site  = "north-1"
[cluster.c]
group = "g"
id    = "43"
`)})
	if err != nil {
		t.Fatal(err)
	}
	command := func(name string) (string, error) {
		c, _ := set.Lookup(name)
		host, user, err := set.Resolve(c, "", nil)
		if err != nil {
			return "", err
		}
		args, err := set.Command(c, host, user, "/tmp/out", nil)
		return strings.Join(args, "|"), err
	}
	if got, err := command("a"); err != nil || got != "x|--id|any form: 42|--region=north-1|a.north-1.example" {
		t.Errorf("%q, %v", got, err)
	}
	if _, err := command("b"); err == nil || err.Error() != "provider x: \"{id}\" names the cluster's id, and the profile gives it none" {
		t.Errorf("no id: %v", err)
	}
	if _, err := command("c"); err == nil || !strings.Contains(err.Error(), "names the cluster's site, and the profile gives it none") {
		t.Errorf("no site: %v", err)
	}
}

// People copy the files in examples/profiles, so each must load as it is, and the one
// for Better Stack must run the command that was tried with a real cluster.
func TestExamples(t *testing.T) {
	files, err := filepath.Glob("../../examples/profiles/*.toml")
	if err != nil || len(files) < 2 {
		t.Fatalf("%v, %v", files, err)
	}
	for _, f := range files {
		if _, err := Load([]string{f}); err != nil {
			t.Error(err)
		}
	}
	set, err := Load([]string{"../../examples/profiles/betterstack.toml"})
	if err != nil {
		t.Fatal(err)
	}
	c, ok := set.Lookup("web")
	if !ok || !set.Readonly(c) {
		t.Fatalf("web: there %v, and its key is an admin's, so it must be read-only", ok)
	}
	args, err := set.Command(c, "", "", "OUT", nil)
	want := "betterstack kubernetes-cluster kubeconfig web --availability-zone us-west-2a --fields kubeconfig --output-file OUT --non-interactive"
	if got := strings.Join(args, " "); err != nil || got != want {
		t.Errorf("got  %s\nwant %s\n%v", got, want, err)
	}
}

// LoadWith reads one file's content from memory, there yet or not, and refuses
// what Load would refuse once it was written.
func TestLoadWith(t *testing.T) {
	dir := t.TempDir()
	good := writeProfile(t, dir, "acme.toml", acme)
	path := filepath.Join(dir, "cloud.toml")
	content := okeGroup + "[cluster.q]\ngroup = \"g\"\nid = \"" + ocid + "\"\n"
	files := []string{good}
	set, err := LoadWith(files, path, []byte(content))
	if err != nil {
		t.Fatal(err)
	}
	if c, ok := set.Lookup("q"); !ok || c.Source != path || c.ID != ocid || len(set.Names()) != 4 || len(files) != 1 {
		t.Errorf("%v, %v, %v", c, set.Names(), files)
	}
	if _, err := os.Stat(path); err == nil {
		t.Error("nothing is written")
	}
	writeProfile(t, dir, "cloud.toml", "broken [")
	if set, err = LoadWith([]string{good, path}, path, []byte(content)); err != nil || len(set.Names()) != 4 || len(set.Files) != 2 {
		t.Errorf("the content given stands for the file's: %v", err)
	}
	if _, err := LoadWith([]string{good}, path, []byte(content+"[cluster.prod1]\ngroup = \"lab\"\n")); err == nil || !strings.Contains(err.Error(), "cluster prod1 is defined in "+good+" and in "+path) {
		t.Errorf("a name another file has: %v", err)
	}
}

func TestLoadRefusesMistakes(t *testing.T) {
	dir := t.TempDir()
	good := writeProfile(t, dir, "good.toml", acme)
	cases := map[string]struct{ content, want string }{
		"dup-cluster":      {"[provider.x]\ncommand = [\"t\"]\n[group.g]\nprovider = \"x\"\n[cluster.prod1]\ngroup = \"g\"\n", "cluster prod1 is defined in"},
		"bad-color":        {"[provider.x]\ncommand = [\"t\"]\n[group.g]\nprovider = \"x\"\ncolor = \"plaid\"\n[cluster.q]\ngroup = \"g\"\n", "color \"plaid\" is not one of"},
		"dup-provider":     {"[provider.acme]\ncommand = [\"t\"]\n", "provider acme is defined in"},
		"unknown-key":      {"[provider.y]\ncommand = [\"t\"]\ncolour = \"red\"\n", "unknown key(s): provider.y.colour"},
		"no-group":         {"[cluster.lonely]\n", "has no group"},
		"missing-group":    {"[cluster.q]\ngroup = \"nope\"\n", "names group nope, which no profile defines"},
		"no-provider":      {"[group.bare]\n[cluster.q]\ngroup = \"bare\"\n", "has no provider"},
		"bad-provider":     {"[group.g2]\nprovider = \"ghost\"\n", "names provider ghost, which no profile defines"},
		"bad-kind":         {"[provider.k]\nkind = \"magic\"\ncommand = [\"t\"]\n", "kind must be command, oidc or a cloud's (eks, aks, gke, oke), not \"magic\""},
		"no-command":       {"[provider.k]\n", "needs a command"},
		"bad-regexp":       {"[provider.k]\ncommand = [\"t\"]\nrejected = \"(\"\n", "rejected:"},
		"bad-timeout":      {"[provider.k]\ncommand = [\"t\"]\ntimeout = \"soon\"\n", "is not a duration"},
		"bad-name":         {"[provider.x]\ncommand = [\"t\"]\n[group.g]\nprovider = \"x\"\n[cluster.\"bad/name\"]\ngroup = \"g\"\n", "a name takes letters"},
		"alias-is-cluster": {"[provider.x]\ncommand = [\"t\"]\n[group.g]\nprovider = \"x\"\n[cluster.q]\ngroup = \"g\"\naliases = [\"prod1\"]\n", "alias prod1 is also a cluster"},
		"alias-dup":        {"[provider.x]\ncommand = [\"t\"]\n[group.g]\nprovider = \"x\"\n[cluster.q]\ngroup = \"g\"\naliases = [\"main\"]\n", "alias main points at both"},
		"template-type":    {"[provider.k]\ncommand = [\"t\"]\nhost = 3\n", "a template is a string or a list of strings"},
		"syntax":           {"[provider.k\n", "zz-syntax.toml"},
		"cloud-command":    {"[provider.o]\nkind = \"oke\"\ncommand = [\"t\"]\n", "command has no meaning for kind oke"},
		"cloud-secret":     {"[provider.o]\nkind = \"oke\"\nsecret = \"prompt\"\n", "secret has no meaning for kind oke"},
		"cloud-user":       {"[provider.o]\nkind = \"oke\"\nuser = \"jane\"\n", "user has no meaning for kind oke"},
		"cloud-account":    {"[provider.o]\nkind = \"oke\"\naccount = \"--config-file=x\"\n", "is not an account's name"},
		"cloud-auth":       {"[provider.o]\nkind = \"oke\"\nauth = \"--debug\"\n", "is not a word such as security_token"},
		"command-account":  {"[provider.k]\ncommand = [\"t\"]\naccount = \"work\"\n", "account and auth go with a cloud's kind"},
		"eks-auth":         {"[provider.e]\nkind = \"eks\"\nauth = \"sso\"\n", "auth has no meaning for kind eks: aws signs in as it is set up"},
		"eks-endpoint":     {strings.ReplaceAll(okeGroup, "oke", "eks") + "[cluster.q]\ngroup = \"g\"\nid = \"arn:aws:eks:us-west-2:111122223333:cluster/web\"\nendpoint = \"public\"\n", "endpoint has no meaning for kind eks"},
		"eks-other-id":     {strings.ReplaceAll(okeGroup, "oke", "eks") + "[cluster.q]\ngroup = \"g\"\nid = \"" + ocid + "\"\n", "is not a cluster's in AWS (arn:aws:eks:REGION:ACCOUNT:cluster/NAME)"},
		"gke-endpoint":     {strings.ReplaceAll(okeGroup, "oke", "gke") + "[cluster.q]\ngroup = \"g\"\nid = \"projects/shop/locations/us-east1/clusters/web\"\nendpoint = \"legacy\"\n", "endpoint \"legacy\" is not one of public, private, dns"},
		"gke-auth":         {"[provider.a]\nkind = \"gke\"\nauth = \"api_key\"\n", "auth has no meaning for kind gke"},
		"aks-account":      {"[provider.a]\nkind = \"aks\"\naccount = \"work\"\n", "account has no meaning for kind aks, whose clusters' ids name it"},
		"cloud-no-id":      {okeGroup + "[cluster.q]\ngroup = \"g\"\n", "needs the cluster's id (kcx cloud oci adds clusters with theirs)"},
		"cloud-bad-id":     {okeGroup + "[cluster.q]\ngroup = \"g\"\nid = \"--file=/etc/x\"\n", "is not a cluster's in Oracle Cloud (ocid1.cluster.REALM.REGION.UNIQUE)"},
		"cloud-host":       {okeGroup + "[cluster.q]\ngroup = \"g\"\nid = \"" + ocid + "\"\nhost = \"x\"\n", "host and user have no meaning for provider o of kind oke"},
		"cloud-endpoint":   {okeGroup + "[cluster.q]\ngroup = \"g\"\nid = \"" + ocid + "\"\nendpoint = \"--debug\"\n", "endpoint \"--debug\" is not one of public, private, vcn-hostname, legacy"},
		"command-endpoint": {"[cluster.q]\ngroup = \"lab\"\nendpoint = \"private\"\n", "endpoint goes with a cloud's provider"},
	}
	for name, tc := range cases {
		bad := writeProfile(t, filepath.Join(dir, name), "zz-"+name+".toml", tc.content)
		_, err := Load([]string{good, bad})
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: expected %q, got %v", name, tc.want, err)
		}
	}
	if _, err := Load([]string{good, filepath.Join(dir, "missing.toml")}); err == nil {
		t.Error("a named file that is missing must be an error")
	}
	// No profiles at all is a valid, empty set.
	set, err := Load(nil)
	if err != nil || len(set.Names()) != 0 {
		t.Fatalf("empty: %v %v", set, err)
	}
	if _, ok := set.Lookup("anything"); ok {
		t.Fatal("empty set found something")
	}
}

// An entry that names an unset or empty variable is skipped, never rendered
// without it; with none left, the error names what was missing.
func TestRenderFirstSkipsUnsetVariables(t *testing.T) {
	env := func(k string) string { return map[string]string{"USER": "jane", "EMPTY": ""}[k] }
	none := func(string) string { return "" }
	for _, c := range []struct {
		name   string
		t      Template
		getenv func(string) string
		want   string
		err    string
	}{
		{"the first set entry wins", Template{"{env.ACME_USER}", "ADM{env.USER}"}, env, "ADMjane", ""},
		{"a prefix alone is no user", Template{"{env.ACME_USER}", "ADM{env.USER}"}, none, "", "ACME_USER and USER are not set"},
		{"empty counts as unset", Template{"{env.EMPTY}"}, env, "", "EMPTY is not set"},
		{"one variable of two missing", Template{"{env.USER}-{env.ACME_USER}"}, env, "", "ACME_USER is not set"},
		{"each name once, in order", Template{"{env.A}", "x{env.A}", "{env.B}{env.C}"}, none, "", "A, B and C are not set"},
		{"a later entry without variables", Template{"svc-{env.ACME_USER}", "fallback"}, env, "fallback", ""},
		{"no getenv", Template{"{env.USER}"}, nil, "", "USER is not set"},
		{"nothing to render", Template{}, env, "", ""},
		{"an empty entry", Template{""}, env, "", ""},
	} {
		got, err := RenderFirst(c.t, Vars{Name: "n", Getenv: c.getenv})
		msg := ""
		if err != nil {
			msg = err.Error()
			var unset *UnsetError
			if !errors.As(err, &unset) {
				t.Errorf("%s: %T, want *UnsetError", c.name, err)
			}
		}
		if got != c.want || msg != c.err {
			t.Errorf("%s: %q, %q; want %q, %q", c.name, got, msg, c.want, c.err)
		}
	}
	// A typo is an error even in an entry that would be skipped.
	if _, err := RenderFirst(Template{"{env.NOPE}{usr}", "x"}, Vars{Getenv: none}); err == nil || !strings.Contains(err.Error(), "unknown placeholder {usr}") {
		t.Fatalf("typo in a skipped entry: %v", err)
	}
}

func TestResolveNamesTheMissingVariable(t *testing.T) {
	dir := t.TempDir()
	set, err := Load([]string{writeProfile(t, dir, "acme.toml", acme)})
	if err != nil {
		t.Fatal(err)
	}
	none := func(string) string { return "" }
	c, _ := set.Lookup("prod1")
	if _, _, err := set.Resolve(c, "", none); err == nil || err.Error() != "cluster prod1: user: ACME_USER and USER are not set; or name the user with -u" {
		t.Fatalf("no user: %v", err)
	}
	if _, user, err := set.Resolve(c, "svc-jane", none); err != nil || user != "svc-jane" {
		t.Fatalf("-u wins: %q %v", user, err)
	}
	set.Providers["acme"].Host = Template{"{name}.{env.ACME_DOMAIN}"}
	if _, _, err := set.Resolve(c, "svc-jane", none); err == nil || err.Error() != "cluster prod1: host: ACME_DOMAIN is not set" {
		t.Fatalf("no host: %v", err)
	}
}
