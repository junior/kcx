package cloud

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// The test binary stands in for a cloud's tool when this variable is set: it
// says what it read from standard input and what kcx set for aws, on both
// outputs, and fails.
const actAsTool = "KCX_TEST_ACT_AS_TOOL"

func TestMain(m *testing.M) {
	if os.Getenv(actAsTool) != "" {
		in, _ := io.ReadAll(os.Stdin)
		fmt.Printf("out %d %s%s", len(in), strings.Join(os.Args[1:], " "), os.Getenv("AWS_CLI_AUTO_PROMPT"))
		fmt.Fprint(os.Stderr, "err")
		os.Exit(3)
	}
	os.Exit(m.Run())
}

func TestExec(t *testing.T) {
	t.Setenv(actAsTool, "1")
	t.Setenv("AWS_CLI_AUTO_PROMPT", " on")
	for cl, want := range map[*Cloud]string{oke: "out 0 a b c on", eks: "out 0 a b coff"} {
		out, errb, err := cl.Exec(context.Background(), []string{os.Args[0], "a", "b c"})
		if string(out) != want || string(errb) != "err" || err == nil || err.Error() != "exit status 3" {
			t.Errorf("%s: %q, %q, %v", cl.Name, out, errb, err)
		}
	}
	if _, _, err := oke.Exec(context.Background(), []string{"/nonexistent/kcx-test-tool"}); err == nil {
		t.Fatal("a tool that is not there is an error")
	}
}

// What kcx sets for each tool, over the user's own settings. Each keeps the tool
// from asking something, from hiding an answer or from cutting a list short.
func TestEnv(t *testing.T) {
	want := map[string]string{
		"aws":   "AWS_CLI_AUTO_PROMPT=off AWS_CLI_ERROR_FORMAT=legacy",
		"azure": "AZURE_CORE_ONLY_SHOW_ERRORS=no AZURE_DEFAULTS_GROUP= AZURE_DEFAULTS_LOCATION= AZURE_LOCAL_CONTEXT_" + strings.ToUpper(azUser(os.Getenv)) + "=off",
		"gcp":   "CLOUDSDK_CORE_DISABLE_PROMPTS=1 CLOUDSDK_CORE_SHOULD_PROMPT_TO_ENABLE_API=false CLOUDSDK_CORE_USER_OUTPUT_ENABLED=true CLOUDSDK_CORE_VERBOSITY=warning USE_GKE_GCLOUD_AUTH_PLUGIN=True",
	}
	for _, cl := range All {
		var got []string
		for k, v := range cl.Env {
			got = append(got, k+"="+v)
		}
		slices.Sort(got)
		if strings.Join(got, " ") != want[cl.Name] {
			t.Errorf("%s: %q", cl.Name, got)
		}
	}
}

// partly is the answer of a run that succeeds and warns on its other output.
type partly struct{ out, errs string }

// lines is a stand-in for a cloud's tool that knows whole commands: what it
// prints to each, or a failed. It keeps the commands it was given.
type lines struct {
	t       *testing.T
	answers map[string]any
	mu      sync.Mutex
	asked   []string
}

func (l *lines) run(_ context.Context, args []string) ([]byte, []byte, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	line := strings.Join(args, " ")
	l.asked = append(l.asked, line)
	switch a := l.answers[line].(type) {
	case string:
		return []byte(a), []byte("WARNING: a line that means nothing\n"), nil
	case failed:
		return nil, []byte(a), errors.New("exit status 1")
	case partly:
		return []byte(a.out), []byte(a.errs), nil
	}
	l.t.Errorf("no answer prepared for: %s", line)
	return nil, nil, errors.New("exit status 9")
}

func TestClouds(t *testing.T) {
	for _, cl := range All {
		if ByName(cl.Name) != cl || ByName(cl.Kind) != cl || ByKind(cl.Kind) != cl || ByKind(cl.Name) != nil {
			t.Errorf("%s and %s are the same cloud, and %s is its kind", cl.Name, cl.Kind, cl.Kind)
		}
		// An example that kcx itself refuses would mislead.
		if !cl.ValidPlace(cl.PlaceForm) {
			t.Errorf("%s: %s is no %s", cl.Name, cl.PlaceForm, cl.Place)
		}
		if _, ok := cl.Parse(cl.IDForm); ok {
			t.Errorf("%s: %s is a form, and no cluster's id", cl.Name, cl.IDForm)
		}
	}
	if !slices.IsSortedFunc(All, func(x, y *Cloud) int { return strings.Compare(x.Name, y.Name) }) {
		t.Error("the clouds are listed by name")
	}
	if ByName("nosuch") != nil || ByName("") != nil || ByKind("command") != nil || ByKind("") != nil {
		t.Error("only what kcx knows is a cloud")
	}
}

// No cloud takes another's id, nor a word that is none.
func TestParseOneCloudOnly(t *testing.T) {
	for id, want := range map[string]*Cloud{
		"ocid1.cluster.oc1.iad.aaaamadeup":               oke,
		"arn:aws:eks:us-west-2:111122223333:cluster/web": eks,
		"projects/shop/locations/us-east1/clusters/web":  gke,
		"gke_shop_us-east1-b_web":                        gke,
		"/subscriptions/11111111-0000-0000-0000-000000000001/resourceGroups/rg/providers/Microsoft.ContainerService/managedClusters/web": aks,
		"arn:aws:eks:us-west-2:111122223333:nodegroup/web": nil,
		"web": nil,
		"":    nil,
	} {
		for _, cl := range All {
			r, ok := cl.Parse(id)
			if ok != (cl == want) {
				t.Errorf("%s: Parse(%q) = %v", cl.Name, id, ok)
			}
			if again, _ := cl.Parse(r.ID); ok && (again.ID != r.ID || len(r.Tags) == 0 || r.Where == "" || r.home == "") {
				t.Errorf("%s: %+v", cl.Name, r)
			}
			if ok && !slices.ContainsFunc(cl.IDStarts, func(start string) bool { return strings.HasPrefix(id, start) }) {
				t.Errorf("%s: an id that begins like none: %s", cl.Name, id)
			}
		}
	}
}

func TestAccessCheck(t *testing.T) {
	for _, a := range []Access{{}, {Account: "DEFAULT"}, {Account: "my work.2"}, {Auth: "security_token"}, {Account: "x", Auth: "api_key"}} {
		if err := a.Check(); err != nil {
			t.Errorf("%v: %v", a, err)
		}
	}
	for _, a := range []Access{{Account: "--config-file"}, {Account: "-x"}, {Account: "a\nb"}, {Account: " a"}, {Account: "\x1b[31m"}, {Auth: "--debug"}, {Auth: "Security Token"}, {Auth: "x y"}} {
		if err := a.Check(); err == nil {
			t.Errorf("%q passes", a)
		}
	}
	for s, want := range map[string]bool{"us-chicago-1": true, "iad": true, "": false, "-x": false, "us-chicago-1,iad": false, "US": false, "a--b": false, "a-": false} {
		if ValidRegion(s) != want {
			t.Errorf("ValidRegion(%q) = %v", s, !want)
		}
	}
}

func TestSideBySide(t *testing.T) {
	var now, most, done atomic.Int32
	sideBySide(3*atOnce, func(int) {
		n := now.Add(1)
		for m := most.Load(); n > m && !most.CompareAndSwap(m, n); m = most.Load() {
		}
		time.Sleep(5 * time.Millisecond)
		now.Add(-1)
		done.Add(1)
	})
	if done.Load() != 3*atOnce || most.Load() > atOnce || most.Load() < 2 {
		t.Fatalf("%d done, %d at once", done.Load(), most.Load())
	}
	sideBySide(0, func(int) { t.Error("nothing to do") })
}
