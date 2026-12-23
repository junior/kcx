package cli

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
)

// toolLines stands in for a cloud's tool by whole commands: what it prints to
// each, or, after a !, the message it fails with.
type toolLines struct {
	t       *testing.T
	answers map[string]string
	mu      sync.Mutex
	asked   []string
}

func (l *toolLines) run(_ context.Context, args []string) ([]byte, []byte, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	line := strings.Join(args, " ")
	l.asked = append(l.asked, line)
	a, ok := l.answers[line]
	if msg, bad := strings.CutPrefix(a, "!"); bad {
		return nil, []byte(msg), errors.New("exit status 1")
	}
	if !ok {
		l.t.Errorf("no answer prepared for: %s", line)
		return nil, nil, errors.New("exit status 9")
	}
	return []byte(a), nil, nil
}

// awsLines answers for an account with clusters named by region, as "web" or
// "web STATUS"; a region with a ! in place of a name fails with what follows.
func awsLines(t *testing.T, option, account string, regions map[string][]string) *toolLines {
	l := &toolLines{t: t, answers: map[string]string{}}
	who := `{"Account": "` + account + `", "Arn": "arn:aws:iam::` + account + `:user/jane"}`
	l.answers["aws sts get-caller-identity"+option+" --output=json"] = who
	var all []string
	for r, names := range regions {
		all = append(all, `{"RegionName": "`+r+`"}`)
		l.answers["aws sts get-caller-identity"+option+" --output=json --region="+r] = who
		list := "aws eks list-clusters --region=" + r + option + " --output=json"
		if len(names) == 1 && strings.HasPrefix(names[0], "!") {
			l.answers[list] = names[0]
			continue
		}
		var quoted []string
		for _, n := range names {
			name, status, _ := strings.Cut(n, " ")
			if status == "" {
				status = "ACTIVE"
			}
			quoted = append(quoted, `"`+name+`"`)
			l.answers["aws eks describe-cluster --name="+name+" --region="+r+option+" --output=json"] =
				`{"cluster": {"name": "` + name + `", "arn": "` + arn(r, account, name) + `", "status": "` + status + `", "resourcesVpcConfig": {"endpointPublicAccess": ` + map[bool]string{true: "false", false: "true"}[strings.HasPrefix(name, "inner")] + `}}}`
		}
		l.answers[list] = `{"clusters": [` + strings.Join(quoted, ", ") + `]}`
	}
	slices.Sort(all)
	l.answers["aws ec2 describe-regions"+option+" --output=json --region=us-east-1"] = `{"Regions": [` + strings.Join(all, ", ") + `]}`
	return l
}

func arn(region, account, name string) string {
	return "arn:aws:eks:" + region + ":" + account + ":cluster/" + name
}

const jane, other = "111122223333", "444455556666"

// kcx cloud aws: the clusters in every region the account uses, in a group of
// their own, each by its ARN. Regions that say the same are named together.
func TestCloudAWS(t *testing.T) {
	e, l := cloudFixture(t)
	const denied = "!\naws: [ERROR]: An error occurred (AccessDeniedException) when calling the ListClusters operation: User: x is not authorized to perform: eks:ListClusters on resource: arn:aws:eks:"
	f := awsLines(t, "", jane, map[string][]string{"us-east-1": {"web", "api"}, "us-west-2": {"web", "inner CREATING"},
		"eu-west-1": {denied + "eu-west-1:1:cluster/*\n"}, "eu-west-2": {denied + "eu-west-2:1:cluster/*\n"}})
	r := kcxCloud(f.run, e, l, noTerminal, "aws")
	want := "NAME           REGION     STATE  IN-KCX  ID                                                CLOUD-NAME\n" +
		"api            us-east-1  -      -       arn:aws:eks:us-east-1:111122223333:cluster/api    api\n" +
		"web-us-east-1  us-east-1  -      -       arn:aws:eks:us-east-1:111122223333:cluster/web    web\n" +
		"inner          us-west-2  -      -       arn:aws:eks:us-west-2:111122223333:cluster/inner  inner\n" +
		"web-us-west-2  us-west-2  -      -       arn:aws:eks:us-west-2:111122223333:cluster/web    web\n"
	if r.out != want || r.err != "the list may be short: 2 regions gave no full answer; to add a cluster that is not in it: kcx cloud aws ID" ||
		!strings.HasPrefix(r.errs, "kcx: asking AWS for its clusters\nkcx: eu-west-1, eu-west-2: aws: User: x is not authorized to perform: eks:ListClusters (AccessDeniedException)\nkcx: nothing was added") {
		t.Fatalf("%+v\nwant\n%s", r, want)
	}

	r = kcxCloud(f.run, e, l, "2 3\n", "aws", "--region=us-east-1", "--region", "us-west-2")
	path := filepath.Join(l.Profiles, "cloud.toml")
	if want := "AWS (EKS): 4 clusters in 2 regions\n  1) api            us-east-1  -\n  2) web-us-east-1  us-east-1  -  web in AWS\n  3) inner          us-west-2  -\n"; !strings.HasPrefix(r.shown, want) {
		t.Errorf("the menu shows\n%s\nwant\n%s", r.shown, want)
	}
	want = "kcx: added web-us-east-1, inner to " + path + "\nkcx: web-us-east-1 is web in AWS\nkcx: inner has no public endpoint: it answers only from inside its network\n" +
		"kcx: inner may not be ready: AWS calls it creating\nkcx: kcx NAME switches to one of them, and fetches it the first time\n"
	if r.err != "" || r.out != want {
		t.Errorf("%+v\nwant\n%s", r, want)
	}
	if got, want := readTestFile(t, path), cloudHead+`
[provider.aws]
kind = "eks"

[group.aws]
label    = "AWS (EKS)"
color    = "yellow"
provider = "aws"

# "web" in AWS
[cluster.web-us-east-1]
group = "aws"
site  = "us-east-1"
id    = "arn:aws:eks:us-east-1:111122223333:cluster/web"

[cluster.inner]
group = "aws"
site  = "us-west-2"
id    = "arn:aws:eks:us-west-2:111122223333:cluster/inner"
`; got != want {
		t.Errorf("cloud.toml:\n%s\nwant\n%s", got, want)
	}

	// With the same way to sign in, aws may stand for another account by now. Its
	// list does not make the first one's clusters gone, and its cluster of the same
	// name and region gets a name of its own.
	f = awsLines(t, "", other, map[string][]string{"us-east-1": {"web-us-east-1", "inner"}, "us-west-2": {}})
	r = kcxCloud(f.run, e, l, noTerminal, "eks", "--all")
	if r.err != "" || strings.Contains(r.errs, "does not list") || !strings.HasPrefix(r.out, "kcx: added inner-us-east-1, web-us-east-1-us-east-1 to ") {
		t.Errorf("%+v", r)
	}
	f = awsLines(t, "", jane, map[string][]string{"us-east-1": {}, "us-west-2": {"inner"}})
	r = kcxCloud(f.run, e, l, noTerminal, "aws")
	if r.err != "" || !strings.Contains(r.errs, "kcx: AWS does not list web-us-east-1: if it is gone, take it out of "+path+"\n") || strings.Count(r.errs, "does not list") != 1 {
		t.Errorf("%+v", r)
	}
}

// An account of aws's is a profile of its config file, named here or in either
// variable that aws takes it from.
func TestCloudAWSAccounts(t *testing.T) {
	for _, c := range []struct {
		vars env
		args []string
		want string // the account, in the provider
	}{
		{env{}, []string{"--account", "work"}, "work"},
		{env{"AWS_PROFILE": "work", "AWS_DEFAULT_PROFILE": "old"}, nil, "work"},
		{env{"AWS_DEFAULT_PROFILE": "old"}, nil, "old"},
		{env{"AWS_PROFILE": "x"}, []string{"--account=work"}, "work"},
	} {
		e, l := cloudFixture(t)
		for k, v := range c.vars {
			e[k] = v
		}
		f := awsLines(t, " --profile="+c.want, jane, map[string][]string{"us-east-1": {"web"}})
		if r := kcxCloud(f.run, e, l, noTerminal, append([]string{"aws", "web"}, c.args...)...); r.err != "" {
			t.Errorf("%v %v: %+v", c.vars, c.args, r)
			continue
		}
		set := loadProfiles(t, l.Profiles)
		if p := set.ProviderOf(set.Clusters["web"]); p.Name != "aws-"+c.want || p.Account != c.want || p.Auth != "" || set.Groups[p.Name].Label != "AWS (EKS), "+c.want {
			t.Errorf("%v %v: %+v", c.vars, c.args, p)
		}
	}
}

// aws goes by keys in the environment before a profile that is named there. One
// that is named here goes before those, though not for kubectl.
func TestCloudAWSKeys(t *testing.T) {
	const keys, kubectl = "kcx: AWS_ACCESS_KEY_ID is set, and aws goes by that before AWS_PROFILE: unset it for the clusters of ",
		"kcx: AWS_ACCESS_KEY_ID is set: while it is, kubectl signs in with that, not as work\n"
	for _, c := range []struct {
		vars env
		args []string
		want string // the account, in the provider
		said string
	}{
		{env{"AWS_PROFILE": "work", "AWS_DEFAULT_PROFILE": "old"}, nil, "", keys + "work\n"},
		{env{"AWS_PROFILE": "wo\x1b[2Jrk"}, nil, "", keys + `wo\x1b[2Jrk` + "\n"},
		{env{"AWS_PROFILE": "work"}, []string{"--account=work"}, "work", kubectl},
		{env{}, []string{"--account=work"}, "work", kubectl},
		{env{"AWS_PROFILE": "work", "AWS_ACCESS_KEY_ID": ""}, nil, "work", ""},
		{env{}, nil, "", ""},
	} {
		e, l := cloudFixture(t)
		e["AWS_ACCESS_KEY_ID"] = "madeup"
		for k, v := range c.vars {
			e[k] = v
		}
		option := ""
		if c.want != "" {
			option = " --profile=" + c.want
		}
		f := awsLines(t, option, jane, map[string][]string{"us-east-1": {"web"}})
		r := kcxCloud(f.run, e, l, noTerminal, append([]string{"aws", "web"}, c.args...)...)
		if want := c.said + "kcx: asking AWS for its clusters\n"; r.err != "" || r.errs != want {
			t.Errorf("%v %v: %+v, want %q", c.vars, c.args, r, want)
			continue
		}
		set := loadProfiles(t, l.Profiles)
		if p := set.ProviderOf(set.Clusters["web"]); p.Account != c.want {
			t.Errorf("%v %v: %+v", c.vars, c.args, p)
		}
	}
}

// By its ARN a cluster needs no list. Other clouds' options, and ids that are
// not a cluster's, are refused before anything runs.
func TestCloudAWSByID(t *testing.T) {
	e, l := cloudFixture(t)
	f := awsLines(t, "", jane, map[string][]string{"us-west-2": {"web"}})
	id := arn("us-west-2", jane, "web")
	if r := kcxCloud(f.run, e, l, noTerminal, "aws", id); r.err != "" || !strings.HasPrefix(r.out, "kcx: added web to ") || len(f.asked) != 1 {
		t.Errorf("%+v, asked %q", r, f.asked)
	}
	if r := kcxCloud(f.run, e, l, noTerminal, "aws", arn("us-west-2", other, "web")); r.err != "1 cluster not added" ||
		!strings.Contains(r.errs, "aws: it signs in to account 111122223333, and the cluster is in 444455556666; ") {
		t.Errorf("a cluster of the same name in another account: %+v", r)
	}
	f.asked = nil
	for arg, want := range map[string]string{
		"--auth=x":                       "usage: AWS has no --auth: kcx cloud aws takes --all, --account, --region, --readonly, --dry-run",
		"arn:aws:iam::111122223333:root": "usage: arn:aws:iam::111122223333:root is not the id of a cluster in AWS (arn:aws:eks:REGION:ACCOUNT:cluster/NAME)",
	} {
		if r := kcxCloud(f.run, e, l, noTerminal, "aws", arg); r.err != want || len(f.asked) != 0 {
			t.Errorf("%s: %+v, asked %q", arg, r, f.asked)
		}
	}
}

// A kube file that aws wrote names its cluster in its entries, and not in the
// command that gets a token.
func TestCloudAWSKnowsWhatKcxHas(t *testing.T) {
	e, l := cloudFixture(t)
	id := arn("us-west-2", jane, "web")
	writeKubeconfig(t, l.PermFile("shop"), id, id, id, "https://192.0.2.1:443", "")
	f := awsLines(t, "", jane, map[string][]string{"us-west-2": {"web"}})
	if r := kcxCloud(f.run, e, l, noTerminal, "aws", "web"); r.err != "" || !strings.HasPrefix(r.out, "kcx: added shop to ") {
		t.Errorf("the entry takes the name of the file: %+v", r)
	}
	if r := kcxCloud(f.run, e, l, noTerminal, "aws", "web"); r.err != "" || !strings.Contains(r.errs, "in kcx already: shop (") {
		t.Errorf("%+v", r)
	}
}

// Many regions are counted, not named one by one.
func TestCloudAWSWithoutClusters(t *testing.T) {
	e, l := cloudFixture(t)
	six := map[string][]string{"r-1": {}, "r-2": {}, "r-3": {}, "r-4": {}, "r-5": {}, "r-6": {}}
	if r := kcxCloud(awsLines(t, "", jane, six).run, e, l, noTerminal, "aws"); r.err != "" || !strings.HasSuffix(r.errs, "kcx: AWS lists no cluster in any of 6 regions; for one whose id you have: kcx cloud aws ID\n") {
		t.Errorf("%+v", r)
	}
	delete(six, "r-6")
	if r := kcxCloud(awsLines(t, "", jane, six).run, e, l, noTerminal, "aws"); r.err != "" || !strings.HasSuffix(r.errs, "kcx: AWS lists no cluster in r-1, r-2, r-3, r-4, r-5; for one whose id you have: kcx cloud aws ID\n") {
		t.Errorf("%+v", r)
	}
}
