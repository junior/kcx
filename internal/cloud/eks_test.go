package cloud

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// The eks files in testdata are what aws 2.44.7 printed to these commands, in
// answer to a stand-in for Amazon's API, or wrote: every value is made up.

const west = "arn:aws:eks:us-west-2:111122223333:cluster/"

func TestEKSParse(t *testing.T) {
	for id, want := range map[string]string{
		west + "web": "web us-west-2 111122223333",
		"arn:aws-cn:eks:cn-north-1:111122223333:cluster/w":         "w cn-north-1 111122223333",
		"arn:aws-us-gov:eks:us-gov-west-1:111122223333:cluster/w1": "w1 us-gov-west-1 111122223333",
		west + "Web_1-x":                         "Web_1-x us-west-2 111122223333",
		west + strings.Repeat("a", 100):          strings.Repeat("a", 100) + " us-west-2 111122223333",
		west + strings.Repeat("a", 101):          "",
		west:                                     "",
		west + "-x":                              "",
		west + "a b":                             "",
		west + "a\n":                             "",
		west + "a/b":                             "",
		west + "a --profile=x":                   "",
		west + "{env.HOME}":                      "",
		"x " + west + "web":                      "",
		"arn:aws:eks:us-west-2:1111:cluster/web": "", // no account's number
		"arn:aws:eks::111122223333:cluster/web":  "",
		"arn:aws:eks:-west:111122223333:cluster/web":          "",
		"arn:aws:ecs:us-west-2:111122223333:cluster/web":      "", // another service's cluster
		"arn:other:eks:us-west-2:111122223333:cluster/web":    "",
		"arn:aws:eks:us-west-2:111122223333:nodegroup/web/ng": "",
	} {
		r, ok := eks.Parse(id)
		if got := strings.TrimSpace(r.name + " " + r.region + " " + r.scope); got != want || ok != (want != "") || ok && (r.ID != id || r.Where != r.region) {
			t.Errorf("Parse(%q) = %+v, %v; want %q", id, r, ok, want)
		}
	}
	if r, _ := eks.Parse(west + "web"); strings.Join(r.Tags, " ") != "us-west-2 us-west-2-111122223333" {
		t.Errorf("what tells it from others of its name: %q", r.Tags)
	}
}

func TestEKSFetchArgs(t *testing.T) {
	for account, want := range map[string]string{
		"":          "aws|eks|update-kubeconfig|--name=web|--region=us-west-2|--kubeconfig=/tmp/out",
		"my work-1": "aws|eks|update-kubeconfig|--name=web|--region=us-west-2|--kubeconfig=/tmp/out|--profile=my work-1",
	} {
		if got := strings.Join(eks.FetchArgs(Access{Account: account}, west+"web", "", "/tmp/out"), "|"); got != want {
			t.Errorf("%q:\n%s\nwant\n%s", account, got, want)
		}
	}
}

// Whose sign-in it is comes first, and alone: the account is a part of every id.
// Then the regions the account uses, and in each the clusters, whose state the
// answer does not tell. A region that fails hides none of the others.
func TestEKSList(t *testing.T) {
	o := &lines{t: t, answers: map[string]any{
		"aws sts get-caller-identity --output=json":                 testdata(t, "eks-identity.json"),
		"aws ec2 describe-regions --output=json --region=us-east-1": testdata(t, "eks-regions.json"),
		"aws eks list-clusters --region=us-east-1 --output=json":    testdata(t, "eks-list.json"),
		"aws eks list-clusters --region=us-west-2 --output=json":    failed(testdata(t, "eks-denied.txt")),
		"aws eks list-clusters --region=eu-central-1 --output=json": testdata(t, "eks-list-none.json"),
	}}
	l, err := eks.List(context.Background(), o.run, Access{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	east := "arn:aws:eks:us-east-1:111122223333:cluster/"
	if want := []Cluster{{ID: east + "p1", Name: "p1", Region: "us-east-1"}, {ID: east + "p2", Name: "p2", Region: "us-east-1"}}; !slices.Equal(l.Clusters, want) {
		t.Errorf("clusters: %v, want %v", l.Clusters, want)
	}
	if got := strings.Join(l.Places, " "); got != "eu-central-1 us-east-1 us-west-2" {
		t.Errorf("regions asked: %s", got)
	}
	if len(l.Missed) != 1 || l.Missed[0].Place != "us-west-2" || l.Missed[0].Err.Error() != "aws: User: arn:aws:iam::111122223333:user/jane is not authorized to perform: eks:ListClusters (AccessDeniedException)" {
		t.Errorf("missed: %v", l.Missed)
	}
	if len(o.asked) != 5 || !strings.Contains(o.asked[0], " sts ") || !strings.Contains(o.asked[1], " ec2 ") {
		t.Errorf("asked:\n%s", strings.Join(o.asked, "\n"))
	}
	// Another account's cluster is not gone because this account's list lacks it.
	for id, want := range map[string]bool{east + "x": true, west + "x": false, "arn:aws:eks:us-east-1:444455556666:cluster/x": false, "arn:aws:eks:sa-east-1:111122223333:cluster/x": false} {
		if r, _ := eks.Parse(id); l.Covers(r) != want {
			t.Errorf("Covers(%s) = %v", id, !want)
		}
	}
}

// Named regions are all that is asked, with the profile named. In a part of AWS
// with sign-ins of its own, as here China's, the first of them is asked for the
// account too.
func TestEKSListNamed(t *testing.T) {
	o := &lines{t: t, answers: map[string]any{
		"aws sts get-caller-identity --profile=cn --output=json --region=cn-north-1": `{"Account": "111122223333", "Arn": "arn:aws-cn:sts::111122223333:assumed-role/Admin/jane"}`,
		"aws eks list-clusters --region=cn-north-1 --profile=cn --output=json":       `{"clusters": ["web"]}`,
		"aws eks list-clusters --region=cn-northwest-1 --profile=cn --output=json":   `{"clusters": ["web", "-odd"]}`,
		"aws sts get-caller-identity --profile=cn --output=json":                     `{"Account": "111122223333", "Arn": "arn:aws-cn:iam::111122223333:root"}`,
		"aws ec2 describe-regions --profile=cn --output=json --region=cn-north-1":    `{"Regions": [{"RegionName": "cn-north-1"}]}`,
		"aws sts get-caller-identity --profile=iso --output=json":                    `{"Account": "111122223333", "Arn": "arn:aws-iso:iam::111122223333:user/jane"}`,
		"aws ec2 describe-regions --profile=iso --output=json":                       `{"Regions": []}`,
		"aws sts get-caller-identity --profile=odd --output=json":                    `{"Account": "111122223333", "Arn": "arn:aws:iam::111122223333:user/jane"}`,
		"aws ec2 describe-regions --profile=odd --output=json --region=us-east-1":    `{"Regions": [{"RegionName": "--debug"}]}`,
	}}
	l, err := eks.List(context.Background(), o.run, Access{Account: "cn"}, []string{"cn-north-1", "cn-northwest-1"})
	if err != nil || len(l.Clusters) != 2 || l.Clusters[1].ID != "arn:aws-cn:eks:cn-northwest-1:111122223333:cluster/web" || len(o.asked) != 3 || !strings.HasSuffix(o.asked[0], " --region=cn-north-1") {
		t.Fatalf("%v, %v, asked %q", l, err, o.asked)
	}
	if len(l.Missed) != 1 || l.Missed[0].Err.Error() != "a cluster has a name kcx does not know the form of: -odd" {
		t.Errorf("a name that is none: %v", l.Missed)
	}
	if l, err := eks.List(context.Background(), o.run, Access{Account: "cn"}, nil); err != nil || len(l.Clusters) != 1 {
		t.Errorf("each partition has its own regions: %v, %v", l, err)
	}
	if _, err := eks.List(context.Background(), o.run, Access{Account: "iso"}, nil); err == nil || !strings.Contains(err.Error(), "names no region") {
		t.Errorf("no region: %v", err)
	}
	if l, err := eks.List(context.Background(), o.run, Access{Account: "odd"}, nil); err != nil || len(l.Missed) != 1 || l.Missed[0].Err.Error() != "--debug is not the name of a region" {
		t.Errorf("a region that is none: %v, %v", l, err)
	}
}

func TestEKSListThatFails(t *testing.T) {
	who, regions := "aws sts get-caller-identity --output=json", "aws ec2 describe-regions --output=json --region=us-east-1"
	jane := testdata(t, "eks-identity.json")
	for name, c := range map[string]struct {
		answers map[string]any
		asked   int
		want    string
	}{
		"a sign-in that is over":    {map[string]any{who: failed(testdata(t, "eks-expired.txt"))}, 1, "aws: The security token included in the request is expired (ExpiredToken); " + awsSignIn},
		"no right to list regions":  {map[string]any{who: jane, regions: failed(testdata(t, "eks-denied-regions.txt"))}, 2, "cannot list the regions this account uses, so name one with --region: aws: You are not authorized to perform this operation. User: arn:aws:iam::111122223333:user/jane is not authorized to perform: ec2:DescribeRegions because no identity-based policy allows the ec2:DescribeRegions action (UnauthorizedOperation)"},
		"an answer without account": {map[string]any{who: `{}`}, 1, "aws: it does not say which account it signs in to: "},
		"another output":            {map[string]any{who: "+---+\n"}, 1, "aws: kcx cannot read its answer to sts get-caller-identity --output=json (invalid character '+' looking for beginning of value)"},
		"no output":                 {map[string]any{who: ""}, 1, "aws: kcx cannot read its answer to sts get-caller-identity --output=json (unexpected end of JSON input)"},
	} {
		o := &lines{t: t, answers: c.answers}
		if l, err := eks.List(context.Background(), o.run, Access{}, nil); err == nil || err.Error() != c.want || len(o.asked) != c.asked {
			t.Errorf("%s: %v, %v, asked %q", name, l, err, o.asked)
		}
	}
	// An answer without a list is not an empty list; and a region that is not
	// enabled refuses a sign-in that works.
	for answer, want := range map[any]string{
		`{}`:                                    "aws: its answer holds no list of clusters",
		failed(testdata(t, "eks-badtoken.txt")): "aws: The security token included in the request is invalid (UnrecognizedClientException); the sign-in works, so this may be a region the account has not enabled",
	} {
		o := &lines{t: t, answers: map[string]any{who: jane, "aws eks list-clusters --region=af-south-1 --output=json": answer}}
		if l, err := eks.List(context.Background(), o.run, Access{}, []string{"af-south-1"}); err != nil || len(l.Missed) != 1 || l.Missed[0].Err.Error() != want {
			t.Errorf("%v, %v; want %s", l, err, want)
		}
	}
}

func TestEKSGet(t *testing.T) {
	ask := "aws eks describe-cluster --name=web --region=us-west-2 --output=json"
	as := func(old, new string) string {
		all := testdata(t, "eks-get.json")
		if !strings.Contains(all, old) {
			t.Fatalf("no %s in the answer", old)
		}
		return strings.ReplaceAll(all, old, new)
	}
	web := Cluster{ID: west + "web", Name: "web", Region: "us-west-2", State: "active", Ready: true}
	with := func(f func(c *Cluster)) Cluster { c := web; f(&c); return c }
	for name, c := range map[string]struct {
		answer any
		want   Cluster
		err    string
	}{
		"as the tool prints it": {as("web", "web"), web, ""},
		"no public endpoint":    {as(`"endpointPublicAccess": true`, `"endpointPublicAccess": false`), with(func(c *Cluster) { c.Inside = true }), ""},
		"not told":              {as(`"endpointPublicAccess": true,`, ``), web, ""},
		"updating":              {as("ACTIVE", "UPDATING"), with(func(c *Cluster) { c.State = "updating" }), ""},
		"still being created":   {as("ACTIVE", "CREATING"), with(func(c *Cluster) { c.State, c.Ready = "creating", false }), ""},
		"another account's":     {as("111122223333", "444455556666"), Cluster{}, "aws: it signs in to account 444455556666, and the cluster is in 111122223333; a profile of aws's for that account goes in --account, or in the account key of the provider"},
		"another cluster":       {as("cluster/web", "cluster/api"), Cluster{}, "aws: its answer is about another cluster, or none"},
		"nothing":               {`{}`, Cluster{}, "aws: its answer is about another cluster, or none"},
		"not there": {failed(testdata(t, "eks-nosuch.txt")), Cluster{},
			"aws: No cluster found for name: nosuch (ResourceNotFoundException); the id is of account 111122223333: aws sts get-caller-identity shows which one aws signs in to"},
	} {
		o := &lines{t: t, answers: map[string]any{ask: c.answer}}
		got, errs := eks.Get(context.Background(), o.run, Access{}, []string{west + "web"})
		if got[0] != c.want || errText(errs[0]) != c.err {
			t.Errorf("%s: %+v, %v; want %+v, %s", name, got[0], errs[0], c.want, c.err)
		}
	}
	o := &lines{t: t}
	if _, errs := eks.Get(context.Background(), o.run, Access{}, []string{west + "a --debug"}); errs[0] == nil || len(o.asked) != 0 {
		t.Errorf("%v, %v", errs, o.asked)
	}
}

func errText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

// aws finds a cluster by its name, in whatever account it signs in to.
func TestEKSFetched(t *testing.T) {
	file := filepath.Join("testdata", "eks-kubeconfig.yaml")
	if err := eks.Fetched(Access{}, west+"web", file); err != nil {
		t.Error(err)
	}
	if err := eks.Fetched(Access{}, "arn:aws:eks:us-west-2:444455556666:cluster/web", file); err == nil || !strings.HasPrefix(err.Error(), "aws: it signs in to account 111122223333, and the cluster is in 444455556666; ") {
		t.Errorf("another account's: %v", err)
	}
	if err := eks.Fetched(Access{}, west+"api", file); err == nil || err.Error() != "aws: its answer is about another cluster, or none" {
		t.Errorf("another cluster's: %v", err)
	}
	empty := filepath.Join(t.TempDir(), "empty")
	if err := os.WriteFile(empty, []byte("apiVersion: v1\nkind: Config\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := eks.Fetched(Access{}, west+"web", empty); err == nil || err.Error() != "aws: its answer is about another cluster, or none" {
		t.Errorf("none: %v", err)
	}
	if err := eks.Fetched(Access{}, west+"web", empty+".gone"); err == nil {
		t.Error("no file")
	}
}

func TestAWSMessage(t *testing.T) {
	for _, c := range []struct{ file, want, advice string }{
		{"eks-expired.txt", "The security token included in the request is expired (ExpiredToken)", awsSignIn},
		{"eks-badtoken.txt", "The security token included in the request is invalid (UnrecognizedClientException)", awsSignIn},
		{"eks-no-login.txt", `Unable to locate credentials. You can configure credentials by running "aws login".`, ""}, // says what to do
		{"eks-login-none.txt", "Error loading login session token: Unable to load a existing login session for session arn:aws:iam::111122223333:user/jane, Please reauthenticate with 'aws login'.", ""},
		{"eks-sso-expired.txt", "The SSO session associated with this profile has expired or is otherwise invalid. To refresh this SSO session run aws sso login with the corresponding profile.", ""},
		{"eks-sso-none.txt", "Error loading SSO Token: Token for my does not exist", awsSignIn},
		{"eks-sso-over.txt", "Error when retrieving token from sso: Token has expired and refresh failed", awsSignIn},
		{"eks-no-profile.txt", "The config profile (nosuch) could not be found", awsSignIn},
		{"eks-helper.txt", "Error when retrieving credentials from custom-process: the helper says no", awsSignIn},
		{"eks-mfa.txt", "it asks for an MFA code", awsMFA},
		{"eks-network.txt", `Could not connect to the endpoint URL: "https://sts.us-east-1.amazonaws.com/"`, ""},
		{"eks-denied.txt", "User: arn:aws:iam::111122223333:user/jane is not authorized to perform: eks:ListClusters (AccessDeniedException)", ""},
		{"eks-nosuch.txt", "No cluster found for name: nosuch (ResourceNotFoundException)", ""},
		{"eks-creating.txt", "Cluster status is CREATING", ""},
	} {
		if text, advice := awsMessage([]byte(testdata(t, c.file))); text != c.want || advice != c.advice {
			t.Errorf("%s: %q, %q; want %q, %q", c.file, text, advice, c.want, c.advice)
		}
	}
	for _, code := range []string{"ExpiredTokenException", "RequestExpired", "InvalidClientTokenId", "InvalidSignatureException", "SignatureDoesNotMatch", "AuthFailure"} {
		if _, advice := awsMessage([]byte("\naws: [ERROR]: An error occurred (" + code + ") when calling the DescribeRegions operation: No.\n")); advice != awsSignIn {
			t.Errorf("%s: %q", code, advice)
		}
	}
	// Older versions, without a mark before the message; more than one paragraph;
	// a helper's own lines; and the reason a policy gives, which is kept.
	for out, want := range map[string]string{
		"": "failed (exit status 254)",
		"\r\naws: [ERROR]: An error occurred (ExpiredToken) when calling the ListClusters operation: Over.\r\n\r\nAdditional error details:\r\nx: y\r\n": "Over (ExpiredToken)",
		"\nUnable to locate credentials. You can configure credentials by running \"aws configure\".\n":                                                  `Unable to locate credentials. You can configure credentials by running "aws configure".`,
		"a warning of Python's\n\nAn error occurred (AccessDenied) when calling the GetCallerIdentity operation: No.\n":                                  "No (AccessDenied)",
		"\naws: [ERROR]: Error when retrieving credentials from custom-process: one\ntwo\n":                                                              "Error when retrieving credentials from custom-process: one two",
		"\naws: [ERROR]: An error occurred (AccessDeniedException) when calling the ListClusters operation: User: arn:aws:iam::1:user/j is not authorized to perform: eks:ListClusters on resource: arn:aws:eks:us-west-2:1:cluster/* with an explicit deny in a service control policy\n": "User: arn:aws:iam::1:user/j is not authorized to perform: eks:ListClusters with an explicit deny in a service control policy (AccessDeniedException)",
		"\naws: [ERROR]: An error occurred (AccessDenied) when calling the AssumeRole operation: User: arn:aws:iam::1:user/j is not authorized to perform: sts:AssumeRole on resource: arn:aws:iam::2:role/admin\n":                                                                        "User: arn:aws:iam::1:user/j is not authorized to perform: sts:AssumeRole on resource: arn:aws:iam::2:role/admin (AccessDenied)",
		"\naws: [ERROR]: An error occurred (AccessDeniedException) when calling the DescribeCluster operation: No on resource: arn:aws-us-gov:eks:us-gov-west-1:1:cluster/web\n":                                                                                                           "No (AccessDeniedException)",
	} {
		if got := eks.Failed([]byte(out), errors.New("exit status 254")).Text; got != want {
			t.Errorf("%q: %q, want %q", out, got, want)
		}
	}
}
