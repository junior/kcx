package cloud

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/junior/kcx/v2/internal/kubeconfig"
)

// eks is Amazon Elastic Kubernetes Service, through AWS's command line, aws.
var eks = &Cloud{
	Name:        "aws",
	Kind:        "eks",
	Title:       "AWS",
	Label:       "AWS (EKS)",
	Color:       "yellow",
	Tool:        "aws",
	IDForm:      "arn:aws:eks:REGION:ACCOUNT:cluster/NAME",
	IDStarts:    []string{"arn:"},
	Place:       "region",
	PlaceForm:   "us-east-1",
	ValidPlace:  ValidRegion,
	AccountVars: []string{"AWS_PROFILE", "AWS_DEFAULT_PROFILE"},
	KeyVar:      "AWS_ACCESS_KEY_ID",
	// The user's settings may have aws ask for a command's options, which fails
	// without a terminal, or print its errors as a table.
	Env:       map[string]string{"AWS_CLI_AUTO_PROMPT": "off", "AWS_CLI_ERROR_FORMAT": "legacy"},
	Parse:     eksParse,
	fetchArgs: eksFetchArgs,
	list:      eksList,
	get:       eksGet,
	message:   awsMessage,
	fetched:   eksFetched,
}

const (
	awsSignIn = "sign in with aws login, aws sso login or aws configure; --account names a profile of aws's"
	awsMFA    = "run aws sts get-caller-identity once in a terminal, with the same --profile: aws keeps the session it gets"
)

// clusterARN is the form of an id: the partition, the region, the account and the
// name, as EKS allows it.
var clusterARN = regexp.MustCompile(`^arn:(aws[a-z-]*):eks:([a-z0-9]+(?:-[a-z0-9]+)+):([0-9]{12}):cluster/([0-9A-Za-z][0-9A-Za-z_-]{0,99})$`)

func eksParse(id string) (Ref, bool) {
	m := clusterARN.FindStringSubmatch(id)
	if m == nil {
		return Ref{}, false
	}
	region, account, name := m[2], m[3], m[4]
	return Ref{ID: id, Where: region, Tags: []string{region, region + "-" + account},
		name: name, region: region, scope: account, home: account + "/" + region}, true
}

// aws is a command line of aws's with the account to use, one of the profiles in
// its config file. Without one aws takes its own default.
func aws(a Access, words ...string) []string {
	args := append([]string{"aws"}, words...)
	if a.Account != "" {
		args = append(args, "--profile="+a.Account)
	}
	return args
}

// awsJSON is aws for an answer kcx can read, whatever the user's settings say.
func awsJSON(a Access, words ...string) []string { return append(aws(a, words...), "--output=json") }

// eksFetchArgs has aws write the kubeconfig. With an account it writes that into
// the file too, as AWS_PROFILE for the command that gets a token.
func eksFetchArgs(a Access, r Ref, _, out string) []string {
	return aws(a, "eks", "update-kubeconfig", "--name="+r.name, "--region="+r.region, "--kubeconfig="+out)
}

// awsRegions are regions that every account of a partition has.
var awsRegions = map[string]string{"aws": "us-east-1", "aws-cn": "cn-north-1", "aws-us-gov": "us-gov-west-1", "aws-eusc": "eusc-de-east-1"}

// awsApart are the regions of a partition with sign-ins of its own, which are
// known nowhere else: China's, the US government's, Europe's sovereign cloud.
var awsApart = regexp.MustCompile(`^(cn|us-gov|eusc|us-iso[a-z]*|eu-iso[a-z]*)-`)

var awsAccount = regexp.MustCompile(`^arn:(aws[a-z-]*):[a-z]+::([0-9]{12}):`)

// eksList asks whose sign-in this is, alone, so that one that does not work is
// reported once: aws names a cluster by its name only, and the account completes
// the id. Then it asks which regions the account uses, and each for its clusters,
// side by side. Their states are not in the answer.
func eksList(ask ask, a Access, regions []string) (Listing, error) {
	var who struct {
		ARN string `json:"Arn"`
	}
	args := awsJSON(a, "sts", "get-caller-identity")
	// The user's own region answers that, or the one for all: a region named here
	// may be one the account has not enabled, which knows no sign-in of its.
	if len(regions) > 0 && awsApart.MatchString(regions[0]) {
		args = append(args, "--region="+regions[0])
	}
	if err := ask(&who, args); err != nil {
		return Listing{}, err
	}
	m := awsAccount.FindStringSubmatch(who.ARN)
	if m == nil {
		return Listing{}, &Failure{Tool: "aws", Text: "it does not say which account it signs in to: " + oneLine(who.ARN)}
	}
	partition, account := m[1], m[2]
	if len(regions) == 0 {
		var ans struct {
			Regions []struct {
				Name string `json:"RegionName"`
			} `json:"Regions"`
		}
		args := awsJSON(a, "ec2", "describe-regions")
		if r := awsRegions[partition]; r != "" {
			args = append(args, "--region="+r)
		}
		if err := ask(&ans, args); err != nil {
			return Listing{}, fmt.Errorf("cannot list the regions this account uses, so name one with --region: %w", err)
		}
		for _, r := range ans.Regions {
			regions = append(regions, r.Name)
		}
		if len(regions) == 0 {
			return Listing{}, errors.New("aws names no region that this account uses: name one with --region")
		}
		slices.Sort(regions)
	}
	places := make([]place, len(regions))
	for i, r := range regions {
		places[i] = place{name: r, id: r, home: account + "/" + r}
	}
	return gather(places, func(p place) ([]Cluster, error) {
		if !ValidRegion(p.id) {
			return nil, fmt.Errorf("%s is not the name of a region", oneLine(p.id))
		}
		var ans struct {
			Clusters []string `json:"clusters"`
		}
		if err := ask(&ans, awsJSON(a, "eks", "list-clusters", "--region="+p.id)); err != nil {
			if f := (*Failure)(nil); errors.As(err, &f) && f.unsigned {
				f.Advice, f.unsigned = "the sign-in works, so this may be a region the account has not enabled", false
			}
			return nil, err
		}
		if ans.Clusters == nil {
			return nil, &Failure{Tool: "aws", Text: "its answer holds no list of clusters"}
		}
		var found []Cluster
		var odd error
		for _, name := range ans.Clusters {
			r, ok := eksParse("arn:" + partition + ":eks:" + p.id + ":" + account + ":cluster/" + name)
			if !ok {
				odd = fmt.Errorf("a cluster has a name kcx does not know the form of: %s", oneLine(name))
				continue
			}
			found = append(found, Cluster{ID: r.ID, Name: name, Region: p.id})
		}
		return found, odd
	}), nil
}

// eksGet describes one cluster. aws looks for its name in the account it signs in
// to, so the answer may be about another account's cluster of the same name.
func eksGet(ask ask, a Access, r Ref) (Cluster, error) {
	var ans struct {
		Cluster struct {
			ARN     string `json:"arn"`
			Status  string `json:"status"`
			Network struct {
				Public *bool `json:"endpointPublicAccess"`
			} `json:"resourcesVpcConfig"`
		} `json:"cluster"`
	}
	if err := ask(&ans, awsJSON(a, "eks", "describe-cluster", "--name="+r.name, "--region="+r.region)); err != nil {
		if f := (*Failure)(nil); errors.As(err, &f) && strings.HasSuffix(f.Text, "(ResourceNotFoundException)") {
			f.Advice = "the id is of account " + r.scope + ": aws sts get-caller-identity shows which one aws signs in to"
		}
		return Cluster{}, err
	}
	d := ans.Cluster
	if d.ARN != r.ID {
		return Cluster{}, eksOther(d.ARN, r)
	}
	c := Cluster{ID: r.ID, Name: r.name, Region: r.region, State: strings.ToLower(d.Status)}
	c.Ready = c.State == "active" || c.State == "updating"
	c.Inside = d.Network.Public != nil && !*d.Network.Public
	return c, nil
}

// eksFetched checks that the kubeconfig aws wrote is for the cluster asked for,
// and not for one of the same name in another account: aws calls the file's
// cluster by its id.
func eksFetched(_ Access, r Ref, file string) error {
	cfg, err := kubeconfig.LoadFile(file)
	if err != nil {
		return err
	}
	if cfg.Clusters[r.ID] != nil {
		return nil
	}
	got := ""
	for name := range cfg.Clusters {
		got = name
	}
	return eksOther(got, r)
}

// eksOther is the error when aws answers for got and not for the cluster r.
func eksOther(got string, r Ref) error {
	if other, ok := eksParse(got); ok && other.scope != r.scope {
		return &Failure{Tool: "aws", Text: fmt.Sprintf("it signs in to account %s, and the cluster is in %s", other.scope, r.scope),
			Advice: "a profile of aws's for that account goes in --account, or in the account key of the provider"}
	}
	return &Failure{Tool: "aws", Text: "its answer is about another cluster, or none"}
}

var (
	awsError = regexp.MustCompile(`^An error occurred \((\w+)\)(?: when calling the \w+ operation)?(?: \([^)]*\))?: (.+)$`)
	// awsResource is the part of a refusal that names the cluster asked for, or all
	// of a region's. kcx has said that, and in each region it is another. A role that
	// was refused is news.
	awsResource = regexp.MustCompile(` on resource: arn:aws[a-z-]*:eks:\S+`)
	// awsSSO is a sign-in with SSO that is over, in a message without a code.
	awsSSO = regexp.MustCompile(`\bsso\b`)
	// awsUnsigned are the codes for a sign-in that is over, or never was.
	awsUnsigned = regexp.MustCompile(`^(ExpiredToken|ExpiredTokenException|RequestExpired|InvalidClientTokenId|UnrecognizedClientException|InvalidSignatureException|SignatureDoesNotMatch|AuthFailure|NoCredentials)$`)
)

// awsMessage finds aws's message in what a failed run wrote: what follows the
// mark that newer versions put before it, or what stands last. A code in brackets
// comes first where a service said no.
func awsMessage(output []byte) (text, advice string) {
	all := strings.TrimSpace(strings.ReplaceAll(string(output), "\r\n", "\n"))
	if strings.Contains(all, "Enter MFA code for ") {
		return "it asks for an MFA code", awsMFA
	}
	if _, rest, marked := strings.Cut(all, "aws: [ERROR]:"); marked {
		text, _, _ = strings.Cut(strings.TrimSpace(rest), "\n\n")
	} else {
		text = all[strings.LastIndex(all, "\n\n")+1:]
	}
	text = strings.Join(strings.Fields(text), " ")
	code := ""
	if m := awsError.FindStringSubmatch(text); m != nil {
		code = m[1]
		text = strings.TrimSuffix(awsResource.ReplaceAllString(m[2], ""), ".") + " (" + code + ")"
	}
	low := strings.ToLower(text)
	switch {
	case strings.Contains(low, "aws login"), strings.Contains(low, "aws sso login"), strings.Contains(low, "aws configure"):
		// It says itself what to do.
	case awsUnsigned.MatchString(code), code == "" && (strings.Contains(low, "credentials") || strings.Contains(low, "profile") || awsSSO.MatchString(low)):
		advice = awsSignIn
	}
	return text, advice
}
