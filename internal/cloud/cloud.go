// Package cloud is what kcx knows about the clouds whose clusters it can list
// and fetch: the cloud's own tool, the command lines it takes, the shape of a
// cluster's id, and how to read what the tool prints.
//
// The tool does the work, with the sign-in it already has. kcx speaks to no
// cloud API itself, reads no cloud credentials and stores none.
package cloud

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"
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
	Endpoints []string // what a cluster's endpoint key takes, the default first
	// AccountVar and AuthVar are the variables the tool takes an account and a
	// way to sign in from.
	AccountVar, AuthVar string

	// Region is the region an id names, and false for what is no cluster id of
	// this cloud. An id is checked here before it becomes part of a command.
	Region func(id string) (string, bool)

	fetchArgs func(a Access, id, endpoint, out string) []string
	list      func(ask ask, a Access, regions []string) (Listing, error)
	get       func(ask ask, a Access, id string) (Cluster, error)
	message   func(output []byte) (text, advice string)
}

// All are the clouds kcx knows.
var All = []*Cloud{oke}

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
	Account string // oci --profile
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
	ID       string
	Name     string // any text, and not unique
	Region   string
	State    string // in lower case: active, creating, failed
	Endpoint string // from Get alone: the endpoint a fetch must name, "" for the default
}

// Listing is what a cloud answered when asked for its clusters.
type Listing struct {
	Clusters []Cluster // region by region as asked, by name within one
	Regions  []string  // the regions asked
	Missed   []Missed  // the regions that gave no full answer
}

// Missed is a region that gave no answer, or one kcx could not use in full.
type Missed struct {
	Region string
	Err    error
}

// Run runs a command of a cloud's tool and returns what it wrote. A test gives
// its own.
type Run func(ctx context.Context, args []string) (stdout, stderr []byte, err error)

// Exec is the Run that runs the program. Its standard input is empty and it has
// no terminal, so a tool that would ask something stops instead: oci offers to
// write a config file, and asks for a key's passphrase in every run.
func Exec(ctx context.Context, args []string) (stdout, stderr []byte, err error) {
	cmd := exec.CommandContext(ctx, args[0], args[1:]...)
	noTerminal(cmd)
	cmd.WaitDelay = 2 * time.Second
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	err = cmd.Run()
	return out.Bytes(), errb.Bytes(), err
}

// List asks the cloud for its clusters: in the regions named, or in every
// region the account uses. A region that does not answer is reported in Missed
// and hides none of the others; an error means nothing could be asked.
func (c *Cloud) List(ctx context.Context, run Run, a Access, regions []string) (Listing, error) {
	return c.list(c.asker(ctx, run), a, regions)
}

// Get describes the clusters with these ids, side by side: for each id a
// cluster, or the error at the same place.
func (c *Cloud) Get(ctx context.Context, run Run, a Access, ids []string) ([]Cluster, []error) {
	clusters, errs := make([]Cluster, len(ids)), make([]error, len(ids))
	ask := c.asker(ctx, run)
	sideBySide(len(ids), func(i int) { clusters[i], errs[i] = c.get(ask, a, ids[i]) })
	return clusters, errs
}

// FetchArgs is the command that writes a cluster's kubeconfig to the file out.
func (c *Cloud) FetchArgs(a Access, id, endpoint, out string) []string {
	return c.fetchArgs(a, id, endpoint, out)
}

// ask runs one command of a tool and reads its JSON answer into v.
type ask func(v any, args []string) error

func (c *Cloud) asker(ctx context.Context, run Run) ask {
	return func(v any, args []string) error {
		ctx, cancel := context.WithTimeout(ctx, callTimeout)
		defer cancel()
		stdout, stderr, err := run(ctx, args)
		if err != nil {
			if errors.Is(ctx.Err(), context.DeadlineExceeded) {
				return &Failure{Tool: c.Tool, Text: fmt.Sprintf("no answer within %s", callTimeout)}
			}
			return c.Failed(slices.Concat(stderr, []byte("\n"), stdout), err)
		}
		if len(bytes.TrimSpace(stdout)) == 0 {
			return nil // how oci prints an empty list
		}
		if err := json.Unmarshal(stdout, v); err != nil {
			return &Failure{Tool: c.Tool, Text: fmt.Sprintf("kcx cannot read its answer to %s (%v)", strings.Join(args[1:min(4, len(args))], " "), err)}
		}
		return nil
	}
}

// Failure is a run of a cloud's tool that failed, in the tool's own words.
type Failure struct {
	Tool string
	Text string
	// Advice is what to do about it, set when the tool could not sign in.
	Advice string
}

func (f *Failure) Error() string {
	if f.Advice != "" {
		return f.Tool + ": " + f.Text + "; " + f.Advice
	}
	return f.Tool + ": " + f.Text
}

// Failed is the Failure of a run that wrote output and ended with err.
func (c *Cloud) Failed(output []byte, err error) *Failure {
	text, advice := c.message(output)
	f := &Failure{Tool: c.Tool, Text: oneLine(text), Advice: advice}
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
