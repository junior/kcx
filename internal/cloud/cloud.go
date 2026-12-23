// Package cloud is what kcx knows about the clouds whose clusters it can list
// and fetch: the cloud's own tool, the command lines it takes, the shape of a
// cluster's id, and how to read what the tool prints.
//
// The tool does the work, with the sign-in it already has. kcx speaks to no
// cloud API itself, reads no cloud credentials and stores none.
package cloud

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/junior/kcx/v2/internal/kubeconfig"
)

const (
	// callTimeout bounds one command of a cloud's tool that lists or describes.
	callTimeout = 30 * time.Second
	// atOnce is how many such commands run side by side.
	atOnce = 8
)

// Cloud is one cloud. The functions hold what differs from one to the next;
// List, Get and FetchArgs are what the rest of kcx calls.
type Cloud struct {
	Name      string   // what kcx cloud calls it: oci
	Kind      string   // the kind of its providers in a profile: oke
	Title     string   // Oracle Cloud
	Label     string   // the label of the group its clusters get
	Color     string   // and that group's colour
	Tool      string   // the program: oci
	IDForm    string   // what a cluster's id looks like, for a message
	IDStarts  []string // how one begins, and no cluster's name does
	Endpoints []string // what a cluster's endpoint key takes, the default first
	// Place is what a listing goes through, and the option that names some of
	// them: region. ValidPlace checks a name of one, and PlaceForm is an example.
	Place, PlaceForm string
	ValidPlace       func(string) bool
	// AccountVars and AuthVar are the variables the tool takes an account and a
	// way to sign in from. A cloud has no such choice where they are empty.
	AccountVars []string
	AuthVar     string
	// ChooserVar is a variable that chooses an account without naming it, which
	// Chosen then does.
	ChooserVar string
	// KeyVar is a variable that holds a sign-in itself, which the tool takes before
	// an account of AccountVars, though not before one that a command names.
	KeyVar string
	// Env goes over the variables the tool runs with, where the user's settings
	// could have it ask something or answer in another form.
	Env map[string]string

	// Parse reads a cluster's id, and says false for what is none of this cloud.
	// An id is checked here before it becomes part of a command.
	Parse func(id string) (Ref, bool)

	fetchArgs func(a Access, r Ref, endpoint, out string) []string
	list      func(ask ask, a Access, places []string) (Listing, error)
	chosen    func(ask ask) (string, error)
	get       func(ask ask, a Access, r Ref) (Cluster, error)
	message   func(output []byte) (text, advice string)
	// partial, where a tool may succeed with a part of a list, finds what is missing
	// in what it wrote beside it.
	partial func(stderr []byte) error
	// fetched, where a cloud needs it, looks at the kubeconfig a fetch wrote, and
	// may complete it.
	fetched func(a Access, r Ref, file string) error
	// warning, where kubectl signs in with a program that does not come with the
	// tool, says what is wrong with the command for that: its arguments, and
	// whether the program was found.
	warning func(args []string, found bool) string
	// silent says that the tool prints nothing at all for an empty list.
	silent bool
}

// Ref is what a cluster's id says about it.
type Ref struct {
	ID    string // the id, in the one spelling kcx keeps
	Where string // where the cluster is, for a person: a region
	// Tags tell the cluster from others of its name, the shortest first.
	Tags []string

	// What a command takes beside the id, or in its place, where the id says it;
	// scope is the account.
	name, region, group, scope string

	home string // the part of the cloud whose full list has the cluster
}

// All are the clouds kcx knows.
var All = []*Cloud{eks, aks, gke, oke}

// ByName finds a cloud by the word a person types: its name, or its kind.
func ByName(word string) *Cloud {
	for _, c := range All {
		if word == c.Name || word == c.Kind {
			return c
		}
	}
	return nil
}

// ByKind finds a cloud by the kind of a provider in a profile.
func ByKind(kind string) *Cloud {
	for _, c := range All {
		if kind == c.Kind {
			return c
		}
	}
	return nil
}

// Access is how the tool signs in: as it is set up, unless a profile names one
// of its accounts, or a way to sign in.
type Access struct {
	Account string // oci --profile, aws --profile, gcloud --account
	Auth    string // oci --auth
}

var authWord = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)

// Check refuses an account or a way to sign in that the tool could read as one
// of its options, or that a terminal would act on.
func (a Access) Check() error {
	if strings.HasPrefix(a.Account, "-") || strings.ContainsFunc(a.Account, unicode.IsControl) || strings.TrimSpace(a.Account) != a.Account {
		return fmt.Errorf("account %q is not an account's name", a.Account)
	}
	if a.Auth != "" && !authWord.MatchString(a.Auth) {
		return fmt.Errorf("auth %q is not a word such as security_token", a.Auth)
	}
	return nil
}

var regionWord = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)

// ValidRegion says whether s has the form of a region's name or code.
func ValidRegion(s string) bool { return regionWord.MatchString(s) }

// Cluster is one cluster, as its cloud describes it.
type Cluster struct {
	ID     string
	Name   string // any text, and not unique
	Region string
	State  string // in lower case: active, creating, failed

	// From Get alone.
	Endpoint string // the endpoint a fetch must name, "" for the default
	Ready    bool   // its state is one to fetch it in
	Inside   bool   // it answers only from inside its network
}

// Listing is what a cloud answered when asked for its clusters.
type Listing struct {
	Clusters []Cluster // place by place as asked, by name within one
	Places   []string  // the places asked, as a person knows them
	Missed   []Missed  // the ones that gave no full answer
	Notes    []string  // what else a person should know about it
	full     []string  // the homes, as in a Ref, of the ones that did
}

// Covers says whether the listing would have the cluster r names, if it were
// still there.
func (l Listing) Covers(r Ref) bool { return slices.Contains(l.full, r.home) }

// Missed is a place that gave no answer, or one kcx could not use in full.
type Missed struct {
	Place string
	Err   error
}

// unused is the answer of a place where the service that runs clusters is not
// switched on, and says so: it has none, which is a full answer.
type unused string

func (u unused) Error() string { return string(u) }

// Run runs a command of a cloud's tool and returns what it wrote. A test gives
// its own.
type Run func(ctx context.Context, args []string) (stdout, stderr []byte, err error)

// Command is exec.CommandContext for a command line of the cloud's tool.
func (c *Cloud) Command(ctx context.Context, args []string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, args[0], args[1:]...)
	quoteForScript(cmd)
	return cmd
}

// Exec is the Run that runs the program. Its standard input is empty and it has
// no terminal, so a tool that would ask something stops instead: oci offers to
// write a config file, and asks for a key's passphrase in every run.
func (c *Cloud) Exec(ctx context.Context, args []string) (stdout, stderr []byte, err error) {
	cmd := c.Command(ctx, args)
	noTerminal(cmd)
	cmd.Env = os.Environ()
	for k, v := range c.Env {
		cmd.Env = append(cmd.Env, k+"="+v)
	}
	cmd.WaitDelay = 2 * time.Second
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	err = cmd.Run()
	return out.Bytes(), errb.Bytes(), err
}

// Chosen asks the tool which account ChooserVar has it use.
func (c *Cloud) Chosen(ctx context.Context, run Run) (string, error) {
	return c.chosen(c.asker(ctx, run))
}

// List asks the cloud for its clusters: in the places named, or in every one the
// account uses. A place that does not answer is reported in Missed and hides
// none of the others; an error means nothing could be asked.
func (c *Cloud) List(ctx context.Context, run Run, a Access, places []string) (Listing, error) {
	l, err := c.list(c.asker(ctx, run), a, places)
	worked := len(l.Missed) < len(l.Places) || slices.ContainsFunc(l.Missed, func(m Missed) bool {
		f := (*Failure)(nil)
		return !errors.As(m.Err, &f) || !f.unsigned
	})
	if err == nil && len(l.Missed) > 0 && !worked {
		return Listing{}, l.Missed[0].Err // a sign-in that works nowhere is one error
	}
	return l, err
}

// Get describes the clusters with these ids, side by side: for each id a
// cluster, or the error at the same place.
func (c *Cloud) Get(ctx context.Context, run Run, a Access, ids []string) ([]Cluster, []error) {
	clusters, errs := make([]Cluster, len(ids)), make([]error, len(ids))
	ask := c.asker(ctx, run)
	sideBySide(len(ids), func(i int) {
		r, ok := c.Parse(ids[i])
		if !ok {
			errs[i] = fmt.Errorf("%s is not the id of a cluster (%s)", oneLine(ids[i]), c.IDForm)
			return
		}
		clusters[i], errs[i] = c.get(ask, a, r)
	})
	return clusters, errs
}

// FetchArgs is the command that writes a cluster's kubeconfig to the file out.
func (c *Cloud) FetchArgs(a Access, id, endpoint, out string) []string {
	r, _ := c.Parse(id)
	return c.fetchArgs(a, r, endpoint, out)
}

// Fetched looks at the kubeconfig that the command of FetchArgs wrote to file. It
// refuses one that is not the cluster's, and adds what the tool leaves out.
func (c *Cloud) Fetched(a Access, id, file string) error {
	if c.fetched == nil {
		return nil
	}
	r, _ := c.Parse(id)
	return c.fetched(a, r, file)
}

// Warning says what keeps kubectl from signing in with the kubeconfig in file, or
// "": the tool says that on the output that a fetch does not show.
func (c *Cloud) Warning(file string, lookPath func(string) (string, error)) string {
	if c.warning == nil {
		return ""
	}
	cfg, err := kubeconfig.LoadFile(file)
	if err != nil {
		return ""
	}
	for _, u := range cfg.AuthInfos {
		if u.Exec != nil {
			_, err := lookPath(u.Exec.Command)
			return c.warning(u.Exec.Args, err == nil)
		}
	}
	return ""
}

// place is one of the parts of a cloud that a listing goes through.
type place struct {
	name string // as a person knows it
	id   string // as the tool takes it
	home string // as a Ref names it
}

// gather asks each place for its clusters, side by side. What a place names
// comes back beside its error too, and a cluster that two of them name counts
// once.
func gather(places []place, clustersIn func(p place) ([]Cluster, error)) Listing {
	type answer struct {
		clusters []Cluster
		err      error
	}
	answers := make([]answer, len(places))
	sideBySide(len(places), func(i int) {
		answers[i].clusters, answers[i].err = clustersIn(places[i])
	})
	var l Listing
	seen := map[string]bool{}
	for i, ans := range answers {
		l.Places = append(l.Places, places[i].name)
		if none := unused(""); errors.As(ans.err, &none) {
			l.Notes = append(l.Notes, places[i].name+": "+none.Error())
			ans.err = nil
		}
		if ans.err != nil {
			l.Missed = append(l.Missed, Missed{Place: places[i].name, Err: ans.err})
		} else {
			l.full = append(l.full, places[i].home)
		}
		slices.SortFunc(ans.clusters, func(x, y Cluster) int {
			return cmp.Or(strings.Compare(x.Name, y.Name), strings.Compare(x.ID, y.ID))
		})
		for _, c := range ans.clusters {
			if !seen[c.ID] {
				seen[c.ID] = true
				l.Clusters = append(l.Clusters, c)
			}
		}
	}
	return l
}

// ask runs one command of a tool and reads its JSON answer into v. That may hold a
// part of a list when there is an error too.
type ask func(v any, args []string) error

func (c *Cloud) asker(ctx context.Context, run Run) ask {
	return func(v any, args []string) error {
		ctx, cancel := context.WithTimeout(ctx, callTimeout)
		defer cancel()
		stdout, stderr, err := run(ctx, args)
		stdout, stderr = asUTF8(stdout), asUTF8(stderr)
		if err != nil {
			if errors.Is(ctx.Err(), context.DeadlineExceeded) {
				return &Failure{Tool: c.Tool, Text: fmt.Sprintf("no answer within %s", callTimeout)}
			}
			return c.Failed(slices.Concat(stderr, []byte("\n"), stdout), err)
		}
		if c.silent && len(bytes.TrimSpace(stdout)) == 0 {
			return nil
		}
		if err := json.Unmarshal(stdout, v); err != nil {
			return &Failure{Tool: c.Tool, Text: fmt.Sprintf("kcx cannot read its answer to %s (%v)", strings.Join(args[1:min(4, len(args))], " "), err)}
		}
		if c.partial != nil {
			return c.partial(stderr)
		}
		return nil
	}
}

// Failure is a run of a cloud's tool that failed, in the tool's own words.
type Failure struct {
	Tool string
	Text string
	// Advice is what to do about it, set when the tool could not sign in, or
	// signed in as someone else.
	Advice   string
	unsigned bool // it could not sign in
}

func (f *Failure) Error() string {
	if f.Advice != "" {
		return f.Tool + ": " + f.Text + "; " + f.Advice
	}
	return f.Tool + ": " + f.Text
}

// Failed is the Failure of a run that wrote output and ended with err.
func (c *Cloud) Failed(output []byte, err error) *Failure {
	text, advice := c.message(asUTF8(output))
	f := &Failure{Tool: c.Tool, Text: oneLine(text), Advice: advice, unsigned: advice != ""}
	if f.Text == "" {
		f.Text = fmt.Sprintf("failed (%v)", err)
	}
	return f
}

// oneLine makes a tool's message fit for a line on a terminal: control and
// format characters become spaces, and a long text is cut.
func oneLine(s string) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			return ' '
		}
		return r
	}, s)
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > 300 {
		s = string(r[:300]) + "..."
	}
	return s
}

// sideBySide calls f(0) to f(n-1), a few at a time, and waits for them all.
func sideBySide(n int, f func(i int)) {
	var wg sync.WaitGroup
	slots := make(chan struct{}, atOnce)
	for i := range n {
		slots <- struct{}{}
		wg.Go(func() {
			defer func() { <-slots }()
			f(i)
		})
	}
	wg.Wait()
}
