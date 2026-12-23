package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"

	"github.com/junior/kcx/v2/internal/cloud"
	"github.com/junior/kcx/v2/internal/kubeconfig"
	"github.com/junior/kcx/v2/internal/layout"
	"github.com/junior/kcx/v2/internal/picker"
	"github.com/junior/kcx/v2/internal/profile"
)

// cloudFileName is the profile file kcx cloud writes, in the profiles directory.
// The other files there are the user's, and kcx writes to none of them.
const cloudFileName = "cloud.toml"

// cloudHead starts a new cloud.toml.
const cloudHead = `# The clusters kcx cloud added, each by its id in its cloud. Edit it as you like:
# kcx only adds to the end. kcx before 2.3.0 cannot read this file, and then loads
# no profile at all.
`

const cloudUsage = "kcx cloud [CLOUD [NAME|ID...] [--all] [--account A] [--auth TYPE] [--region R|--subscription S|--project P]... [--readonly] [--dry-run]]"

// cloudArgs is what kcx cloud accepts, with a cloud's name first.
type cloudArgs struct {
	cloud         *cloud.Cloud
	names, ids    []string // the clusters to add, by what they are called and by id
	all           bool
	access        cloud.Access
	places        []string // the regions, subscriptions or projects to look in
	readonly, dry bool
}

func parseCloud(args []string) (cloudArgs, error) {
	o := cloudArgs{cloud: cloud.ByName(args[0])}
	if strings.HasPrefix(args[0], "-") {
		return o, usagef("name the cloud first: %s", cloudUsage)
	}
	if o.cloud == nil {
		var known []string
		for _, c := range cloud.All {
			known = append(known, c.Name+" ("+c.Title+")")
		}
		return o, usagef("kcx cloud knows %s, not %s", strings.Join(known, ", "), printable(args[0]))
	}
	placeOption, takes := "--"+o.cloud.Place, cloudOptions(o.cloud)
	startsID := func(arg string) bool {
		return slices.ContainsFunc(o.cloud.IDStarts, func(start string) bool { return strings.HasPrefix(arg, start) })
	}
	for i := 1; i < len(args); i++ {
		arg := args[i]
		option, value, inline := strings.Cut(arg, "=")
		if takesValue(option) {
			if !slices.Contains(takes, option) {
				return o, usagef("%s has no %s: kcx cloud %s takes %s", o.cloud.Title, option, o.cloud.Name, strings.Join(takes, ", "))
			}
			if !inline && i+1 < len(args) {
				i++
				value = args[i]
			}
			if value == "" {
				return o, usagef("%s needs a value", option)
			}
		}
		ref, isID := o.cloud.Parse(arg)
		switch {
		case option == "--account":
			o.access.Account = value
		case option == "--auth":
			o.access.Auth = value
		case option == placeOption:
			if !o.cloud.ValidPlace(value) {
				return o, usagef("%s takes one %s, such as %s, and can be given again; not %s", option, o.cloud.Place, o.cloud.PlaceForm, printable(value))
			}
			o.places = append(o.places, value)
		case arg == "--all":
			o.all = true
		case arg == "--readonly":
			o.readonly = true
		case arg == "--dry-run":
			o.dry = true
		case arg == "" || strings.HasPrefix(arg, "-"):
			return o, usagef("unknown option %s: %s", printable(arg), cloudUsage)
		case isID:
			o.ids = append(o.ids, ref.ID)
		case startsID(arg):
			return o, usagef("%s is not the id of a cluster in %s (%s)", printable(arg), o.cloud.Title, o.cloud.IDForm)
		default:
			o.names = append(o.names, arg)
		}
	}
	if o.all && len(o.names)+len(o.ids) > 0 {
		return o, usagef("--all adds every cluster: give it, or name the clusters")
	}
	return o, nil
}

// cloudOptions are the options that kcx cloud takes for a cloud.
func cloudOptions(cl *cloud.Cloud) []string {
	options := []string{"--all"}
	if len(cl.AccountVars) > 0 {
		options = append(options, "--account")
	}
	if cl.AuthVar != "" {
		options = append(options, "--auth")
	}
	return append(options, "--"+cl.Place, "--readonly", "--dry-run")
}

// takesValue says whether option is one that a cloud takes with a value: this one
// or another.
func takesValue(option string) bool {
	return option == "--account" || option == "--auth" ||
		slices.ContainsFunc(cloud.All, func(cl *cloud.Cloud) bool { return option == "--"+cl.Place })
}

// cmdCloud is `kcx cloud [CLOUD [NAME|ID...]]`: it lists a cloud's clusters
// through the cloud's own tool, and adds the ones the user marks, names or takes
// with --all to a profile file of kcx's own. That stores no credentials: a
// cluster is fetched at its first use, as every profile cluster is. With nothing
// named and no terminal to ask on, it prints the list and changes nothing.
func (a *App) cmdCloud(args []string) error {
	if len(args) == 0 {
		return a.cloudTable()
	}
	o, err := parseCloud(args)
	if err != nil {
		return err
	}
	cl := o.cloud
	// What is listed as one account must be fetched as the same one, so an account
	// that this shell's environment names goes into the profile like one given here.
	for _, v := range cl.AccountVars {
		name := a.getenv(v)
		if o.access.Account != "" || name == "" {
			continue
		}
		if a.getenv(cl.KeyVar) != "" {
			a.warn("%s is set, and %s goes by that before %s: unset it for the clusters of %s", cl.KeyVar, cl.Tool, v, printable(name))
			break
		}
		o.access.Account = name
	}
	if o.access.Auth == "" {
		o.access.Auth = a.getenv(cl.AuthVar)
	}
	if err := o.access.Check(); err != nil {
		return usagef("%s", err)
	}
	// An account given here goes before the keys, but kubectl gets it by its variable.
	if o.access.Account != "" && a.getenv(cl.KeyVar) != "" {
		a.warn("%s is set: while it is, kubectl signs in with that, not as %s", cl.KeyVar, o.access.Account)
	}
	// What can refuse comes before the wait for the cloud.
	p := a.picker()
	if o.all || len(o.names)+len(o.ids) > 0 || p.Available() {
		if err := a.labGuard(); err != nil && !o.dry {
			return err
		}
		if _, err := a.cloudFile(); err != nil {
			return err
		}
	}
	set, err := a.profiles()
	if err != nil {
		return err
	}
	if _, err := lookPath(cl.Tool); err != nil {
		return fmt.Errorf("%s is not on PATH: install %s's command line, which kcx lists and fetches the clusters with", cl.Tool, cl.Title)
	}
	if o.access.Account == "" {
		if o.access.Account, err = a.chosenAccount(cl); err != nil {
			return err
		}
	}
	if len(o.ids) > 0 && len(o.names) == 0 {
		return a.addFromCloud(o, nil, o.ids) // an id needs no list
	}

	a.warn("asking %s for its clusters", cl.Title)
	ctx, interrupted := untilInterrupt()
	l, err := cl.List(ctx, a.runTool(cl), o.access, o.places)
	if interrupted() {
		return exitError{130}
	}
	if err != nil {
		return err
	}
	for _, n := range l.Notes {
		a.warn("%s", printable(n))
	}
	for i, m := range l.Missed {
		if slices.ContainsFunc(l.Missed[:i], func(x cloud.Missed) bool { return x.Err.Error() == m.Err.Error() }) {
			continue // said with the first of them
		}
		where := m.Place
		for _, x := range l.Missed[i+1:] {
			if x.Err.Error() == m.Err.Error() {
				where += ", " + x.Place
			}
		}
		a.warn("%s: %v", printable(where), m.Err)
	}
	var short error
	if n := len(l.Missed); n > 0 {
		short = fmt.Errorf("the list may be short: %s gave no full answer; to add a cluster that is not in it: kcx cloud %s ID", plural(n, cl.Place), cl.Name)
	} else {
		a.cloudGone(set, o, l)
	}
	names := a.cloudNames(set, cl, l.Clusters)
	isNew := func(c cloud.Cluster) bool { return names.has[c.ID] == "" }
	var ids []string
	switch {
	case len(o.names) > 0:
		if ids, err = findNamed(cl, o.names, l.Clusters, names); err != nil {
			return err
		}
		ids = append(ids, o.ids...)
	case len(l.Clusters) == 0:
		if short == nil {
			where := printable(strings.Join(l.Places, ", "))
			if n := len(l.Places); n > 5 {
				where = "any of " + plural(n, cl.Place)
			}
			a.warn("%s lists no cluster in %s; for one whose id you have: kcx cloud %s ID", cl.Title, where, cl.Name)
		}
	case o.all:
		for _, c := range l.Clusters {
			ids = append(ids, c.ID)
		}
	case !p.Available():
		writeColumns(a.stdout, cloudList(l.Clusters, names, true))
		if slices.ContainsFunc(l.Clusters, isNew) {
			a.warn("nothing was added, since there is no terminal to ask on: name the clusters, or give --all")
		}
	case !slices.ContainsFunc(l.Clusters, isNew):
		writeColumns(a.stdout, cloudList(l.Clusters, names, false))
		a.warn("nothing to add: kcx has every cluster listed")
	default:
		regions := map[string]bool{}
		for _, c := range l.Clusters {
			regions[c.Region] = true
		}
		header := fmt.Sprintf("%s: %s in %s", cl.Label, plural(len(l.Clusters), "cluster"), plural(len(regions), "region"))
		if ids, err = p.PickMany(cloudRows(cl, l.Clusters, names, a.paint), "clusters> ", header, "adds"); err != nil {
			return err
		}
	}
	if len(ids) > 0 {
		if err := a.addFromCloud(o, l.Clusters, ids); err != nil {
			return err
		}
	}
	return short
}

// chosenAccount is the account of the setup that this shell's environment has the
// tool use, or "" where it has it use none.
func (a *App) chosenAccount(cl *cloud.Cloud) (string, error) {
	if a.getenv(cl.ChooserVar) == "" {
		return "", nil
	}
	ctx, interrupted := untilInterrupt()
	account, err := cl.Chosen(ctx, a.runTool(cl))
	if interrupted() {
		return "", exitError{130}
	}
	if err != nil {
		return "", err
	}
	return account, cloud.Access{Account: account}.Check()
}

// untilInterrupt is a context that Ctrl-C ends, for running a cloud's tool: that
// has no terminal, so the interrupt reaches kcx alone, which ends the tool with
// itself. interrupted says whether one came, and stops the catching.
func untilInterrupt() (ctx context.Context, interrupted func() bool) {
	if signal.Ignored(os.Interrupt) {
		return context.Background(), func() bool { return false }
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	return ctx, func() bool {
		defer stop()
		return ctx.Err() != nil
	}
}

// runTool is how kcx runs a cloud's tool.
func (a *App) runTool(cl *cloud.Cloud) cloud.Run {
	if a.cloudRun != nil {
		return a.cloudRun
	}
	return cl.Exec
}

// cloudTable is `kcx cloud` alone: the clouds kcx knows, whether their tools are
// here, and how many clusters of each kcx has.
func (a *App) cloudTable() error {
	set, err := a.profiles()
	if err != nil {
		return err
	}
	rows := [][]string{{"CLOUD", "NAME", "TOOL", "CLUSTERS"}}
	for _, cl := range cloud.All {
		tool := cl.Tool + " (not on PATH)"
		if _, err := lookPath(cl.Tool); err == nil {
			tool = cl.Tool + " (found)"
		}
		rows = append(rows, []string{cl.Name, cl.Label, tool, fmt.Sprint(len(a.cloudNames(set, cl, nil).has))})
	}
	writeColumns(a.stdout, rows)
	a.warn("kcx cloud CLOUD lists the clusters there, and adds the ones you mark")
	return nil
}

// cloudFile is the file kcx cloud writes: cloud.toml in the profiles directory,
// or, where KCX_PROFILES lists several places, the cloud.toml it names, else one
// in the first directory.
func (a *App) cloudFile() (string, error) {
	dir := ""
	for _, s := range a.profileSources() {
		info, err := os.Stat(s)
		isDir := err == nil && info.IsDir()
		switch {
		case s == "":
		case filepath.Base(s) == cloudFileName && !isDir:
			return s, nil
		case dir == "" && (isDir || errors.Is(err, os.ErrNotExist) && !strings.HasSuffix(s, ".toml")):
			dir = s
		}
	}
	if dir == "" {
		return "", fmt.Errorf("KCX_PROFILES names no directory, and kcx cloud writes to no file but its own, %s: add a directory, or that file", cloudFileName)
	}
	return filepath.Join(dir, cloudFileName), nil
}

// clusterNames are the names of a cloud's clusters in kcx, by id: those kcx has,
// and those the others would get.
type clusterNames struct{ has, would map[string]string }

func (n clusterNames) of(id string) string {
	if name, ok := n.has[id]; ok {
		return name
	}
	return n.would[id]
}

// cloudNames finds which of the clusters kcx has: by the id in a profile, by an
// id that a command provider takes as the host (how one was added before kcx knew
// the cloud), and by the id a profile cluster's kube file signs in with. The
// others get a name: that of a kube file with their id, else the cloud's, made to
// fit; and where that name is not free, or the list has it twice, with what tells
// the cluster from the others of its name, such as its region.
func (a *App) cloudNames(set *profile.Set, cl *cloud.Cloud, list []cloud.Cluster) clusterNames {
	n := clusterNames{has: map[string]string{}, would: map[string]string{}}
	// The names that something has, in lower case: a file system may not tell Web
	// from web. A context's counts, and a kind cluster's short one: kcx NAME finds
	// those before it looks at the profiles.
	taken := map[string]bool{}
	take := func(name string) { taken[strings.ToLower(name)] = true }
	free := func(name string) bool { return !taken[strings.ToLower(name)] }
	for _, w := range commandWords {
		take(w)
	}
	has := func(id, name string) {
		if r, ok := cl.Parse(id); ok && n.has[r.ID] == "" {
			n.has[r.ID] = name
		}
	}
	for _, name := range set.Names() {
		c := set.Clusters[name]
		take(name)
		for _, alias := range c.Aliases {
			take(alias)
		}
		has(c.ID, name)
		for _, h := range c.Host {
			has(h, name)
		}
	}
	files := map[string]string{} // the kube files that no profile knows, by id
	for _, f := range layout.DirFiles(a.lay.Perm) {
		name := strings.TrimSuffix(filepath.Base(f), ".yaml")
		take(name)
		id := kubeID(cl, f)
		if c, ok := set.Lookup(name); !ok && id != "" && layout.ValidName(name) {
			files[id] = name
		} else if ok && c.ID == "" {
			has(id, c.Name)
		}
	}
	for _, f := range layout.DirFiles(a.lay.Temp) {
		name, _ := layout.SplitTemp(f)
		take(name)
	}
	if ctxs, err := a.store().Contexts(); err == nil {
		for _, c := range ctxs {
			take(c)
			take(strings.TrimPrefix(c, "kind-"))
		}
	}

	give := func(c cloud.Cluster, name string) {
		n.would[c.ID] = name
		take(name)
	}
	// The clusters of one name, over the whole list and those kcx has too, so that
	// each is offered under the same name the next time.
	same := map[string][]cloud.Ref{}
	key := func(c cloud.Cluster) string { return strings.ToLower(fitName(c.Name, "")) }
	for _, c := range list {
		ref, _ := cl.Parse(c.ID)
		same[key(c)] = append(same[key(c)], ref)
	}
	var clash []cloud.Cluster
	for _, c := range list {
		name := fitName(c.Name, "")
		switch {
		case n.has[c.ID] != "":
		case files[c.ID] != "":
			give(c, files[c.ID])
		case len(same[key(c)]) == 1 && free(name):
			give(c, name)
		default:
			clash = append(clash, c)
		}
	}
	for _, c := range clash {
		ref, _ := cl.Parse(c.ID)
		name, tag := "", ""
		// All of one name get the same kind of tag: the first that no two share.
		for i := range ref.Tags {
			tag = ref.Tags[i]
			if name = fitName(c.Name, tag); free(name) && allDiffer(same[key(c)], i) {
				break
			}
		}
		for i := 2; !free(name); i++ {
			name = fitName(c.Name, fmt.Sprintf("%s-%d", tag, i))
		}
		give(c, name)
	}
	return n
}

// allDiffer says whether no two of the clusters have the same tag at place i.
func allDiffer(refs []cloud.Ref, i int) bool {
	seen := map[string]bool{}
	for _, r := range refs {
		if seen[r.Tags[i]] {
			return false
		}
		seen[r.Tags[i]] = true
	}
	return true
}

// kubeID is the id of the cluster that a kube file's one context signs in to, ""
// when the file names none of this cloud's: from the command that gets its token,
// or from the names of its entries, which some tools make out of the id.
func kubeID(cl *cloud.Cloud, file string) string {
	cfg, err := kubeconfig.LoadFile(file)
	if err != nil || len(cfg.Contexts) != 1 {
		return ""
	}
	for name, c := range cfg.Contexts {
		words := []string{name, c.Cluster, c.AuthInfo}
		if u := cfg.AuthInfos[c.AuthInfo]; u != nil && u.Exec != nil {
			words = append(u.Exec.Args, words...)
		}
		for _, w := range words {
			if r, ok := cl.Parse(w); ok {
				return r.ID
			}
		}
	}
	return ""
}

// fitName makes a name kcx takes out of a cloud's, with a suffix when there is
// one: what ValidName refuses becomes a -, and a long name is cut. So is a long
// suffix, such as the name of a resource group, whose end tells more.
func fitName(s, suffix string) string {
	if s = plainName(s); s == "" {
		s = "cluster"
	}
	if suffix = plainName(suffix); suffix != "" {
		suffix = "-" + strings.TrimLeft(suffix[max(0, len(suffix)-40):], "-._")
	}
	if room := 63 - len(suffix); len(s) > room {
		s = strings.TrimRight(s[:room], "-._")
	}
	return s + suffix
}

func plainName(s string) string {
	if layout.ValidName(s) {
		return s
	}
	var b strings.Builder
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '.', r == '_':
			b.WriteRune(r)
		case !strings.HasSuffix(b.String(), "-"):
			b.WriteByte('-')
		}
	}
	return strings.Trim(b.String(), "-._")
}

// cloudRows are the picker's rows, a cluster each: its name in kcx, its region
// and state, and, where there is something to say, that kcx has it and what the
// cloud calls it.
func cloudRows(cl *cloud.Cloud, list []cloud.Cluster, names clusterNames, paint func(color, s string) string) []picker.Line {
	var rows []picker.Line
	for _, c := range list {
		var notes []string
		if names.has[c.ID] != "" {
			notes = append(notes, "in kcx already")
		}
		if names.of(c.ID) != c.Name {
			notes = append(notes, printable(c.Name)+" in "+cl.Title)
		}
		rows = append(rows, picker.Line{Value: c.ID, Cols: []string{paint(cl.Color, names.of(c.ID)), c.Region, stateOf(c), strings.Join(notes, ", ")}})
	}
	return rows
}

// stateOf is a cluster's state for a column: - where the cloud's list does not
// tell it.
func stateOf(c cloud.Cluster) string {
	if c.State == "" {
		return "-"
	}
	return printable(c.State)
}

// cloudList is the table kcx cloud prints when it does not ask, with the ids for
// a script. The cloud's own name comes last, since it may hold spaces.
func cloudList(list []cloud.Cluster, names clusterNames, ids bool) [][]string {
	rows := [][]string{{"NAME", "REGION", "STATE", "IN-KCX"}}
	if ids {
		rows[0] = append(rows[0], "ID")
	}
	rows[0] = append(rows[0], "CLOUD-NAME")
	for _, c := range list {
		in := "-"
		if names.has[c.ID] != "" {
			in = "yes"
		}
		row := []string{names.of(c.ID), c.Region, stateOf(c), in}
		if ids {
			row = append(row, c.ID)
		}
		rows = append(rows, append(row, printable(c.Name)))
	}
	return rows
}

// findNamed finds the clusters a person named: by the name in kcx, else by the
// cloud's, else by either without regard to case.
func findNamed(cl *cloud.Cloud, want []string, list []cloud.Cluster, names clusterNames) ([]string, error) {
	var ids []string
	for _, w := range want {
		var hits []string
		for _, same := range []func(c cloud.Cluster) bool{
			func(c cloud.Cluster) bool { return names.of(c.ID) == w },
			func(c cloud.Cluster) bool { return c.Name == w },
			func(c cloud.Cluster) bool {
				return strings.EqualFold(names.of(c.ID), w) || strings.EqualFold(c.Name, w)
			},
		} {
			for _, c := range list {
				if same(c) {
					hits = append(hits, c.ID)
				}
			}
			if len(hits) > 0 {
				break
			}
		}
		switch len(hits) {
		case 0:
			return nil, fmt.Errorf("%s lists no cluster named %s: kcx cloud %s shows what it lists, and an id works too", cl.Title, printable(w), cl.Name)
		case 1:
			ids = append(ids, hits[0])
		default:
			for i, id := range hits {
				hits[i] = names.of(id)
			}
			return nil, fmt.Errorf("%s has %d clusters named %s: name the one you mean, %s", cl.Title, len(hits), printable(w), strings.Join(hits, " or "))
		}
	}
	return ids, nil
}

// cloudGone names the clusters kcx has from this account that the cloud no longer
// lists. Only a full listing can say so, and of the places it went through alone:
// a cluster elsewhere is another account's. Taking one out is the user's.
func (a *App) cloudGone(set *profile.Set, o cloudArgs, l cloud.Listing) {
	for _, name := range set.Names() {
		c := set.Clusters[name]
		p := set.ProviderOf(c)
		ref, _ := o.cloud.Parse(c.ID)
		if p.Cloud() == o.cloud && p.Access() == o.access && l.Covers(ref) && !slices.ContainsFunc(l.Clusters, func(x cloud.Cluster) bool { return x.ID == c.ID }) {
			a.warn("%s does not list %s: if it is gone, take it out of %s", o.cloud.Title, name, c.Source)
		}
	}
}

// addFromCloud adds the clusters with these ids to cloud.toml. Each is described
// by the cloud first: that shows an id that is wrong, and finds the endpoint a
// fetch must name. list is what the cloud listed, nil when it was not asked.
func (a *App) addFromCloud(o cloudArgs, list []cloud.Cluster, ids []string) error {
	cl := o.cloud
	set, err := a.profiles()
	if err != nil {
		return err
	}
	names := a.cloudNames(set, cl, list)
	var ask []string
	had := map[string][]string{} // by profile file
	for _, id := range ids {
		if name := names.has[id]; name != "" {
			src := set.Clusters[name].Source
			had[src] = append(had[src], name)
		} else if !slices.Contains(ask, id) {
			ask = append(ask, id)
		}
	}
	if !o.all {
		for _, src := range sortedKeys(had) {
			a.warn("in kcx already: %s (%s)", strings.Join(had[src], ", "), src)
		}
	}
	if len(ask) == 0 {
		if o.all {
			a.warn("nothing to add: kcx has every cluster listed")
		}
		return nil
	}
	ctx, interrupted := untilInterrupt()
	clusters, errs := cl.Get(ctx, a.runTool(cl), o.access, ask)
	if interrupted() {
		return exitError{130}
	}
	var found []cloud.Cluster
	for i, c := range clusters {
		if errs[i] == nil {
			found = append(found, c)
			continue
		}
		what := names.would[ask[i]]
		if what == "" {
			what = ask[i]
		}
		a.warn("%s: %v", what, errs[i])
	}
	failed := len(ask) - len(found)
	if len(found) > 0 {
		// Someone may have taken minutes to choose, and the cloud some seconds to answer:
		// another kcx may have added clusters, or be about to. So one at a time, and by the
		// profiles as they are now.
		if !o.dry {
			defer a.lay.Lock("cloud")()
		}
		a.set = nil
		if set, err = a.profiles(); err != nil {
			return err
		}
		names = a.cloudNames(set, cl, list)
		found = slices.DeleteFunc(found, func(c cloud.Cluster) bool {
			name := names.has[c.ID]
			if name != "" {
				a.warn("in kcx already: %s (%s)", name, set.Clusters[name].Source)
			}
			return name != ""
		})
	}
	if len(found) > 0 {
		if err := a.writeClusters(o, set, found, list); err != nil {
			return err
		}
	}
	if failed > 0 {
		return fmt.Errorf("%s not added", plural(failed, "cluster"))
	}
	return nil
}

// writeClusters adds clusters to the end of cloud.toml, once the result loads
// beside the other profiles: one name that is there twice would stop them all.
func (a *App) writeClusters(o cloudArgs, set *profile.Set, clusters, list []cloud.Cluster) error {
	cl := o.cloud
	path, err := a.cloudFile()
	if err != nil {
		return err
	}
	old, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	// The names go by the list, as they were shown; a cluster added by its id alone
	// is not in it.
	all := slices.Clone(list)
	for _, c := range clusters {
		if !slices.ContainsFunc(list, func(x cloud.Cluster) bool { return x.ID == c.ID }) {
			all = append(all, c)
		}
	}
	names := a.cloudNames(set, cl, all).would
	text := cloudTables(set, path, o, clusters, names)
	if len(old) == 0 {
		text = cloudHead + text
	} else if old[len(old)-1] != '\n' {
		text = "\n" + text
	}
	data := slices.Concat(old, []byte(text))
	files, err := profile.Files(a.profileSources())
	if err != nil {
		return err
	}
	next, err := profile.LoadWith(files, path, data)
	if err != nil {
		return fmt.Errorf("nothing was written, since the profiles would no longer load: %w", err)
	}
	var added []string
	for _, c := range clusters {
		got := next.Clusters[names[c.ID]]
		if got == nil || got.ID != c.ID || next.ProviderOf(got).Access() != o.access {
			return fmt.Errorf("nothing was written: %s would not read back as %s", names[c.ID], c.ID)
		}
		added = append(added, got.Name)
	}
	if o.dry {
		fmt.Fprint(a.stdout, text)
		a.warn("a dry run: nothing was written; this would go to the end of %s", path)
		return nil
	}
	if err := writeProfileFile(path, data); err != nil {
		return err
	}
	a.set = next
	a.say("added %s to %s", strings.Join(added, ", "), path)
	for i, c := range clusters {
		if added[i] != c.Name {
			a.say("%s is %s in %s", added[i], printable(c.Name), cl.Title)
		}
		if c.Inside {
			a.say("%s has no public endpoint: it answers only from inside its network", added[i])
		}
		if !c.Ready {
			a.say("%s may not be ready: %s calls it %s", added[i], cl.Title, printable(c.State))
		}
	}
	if len(added) == 1 {
		a.say("kcx %s switches to it, and fetches it the first time", added[0])
	} else {
		a.say("kcx NAME switches to one of them, and fetches it the first time")
	}
	return nil
}

// writeProfileFile writes a profile file whole. A link, into someone's dotfiles
// say, stays a link; a file that is there keeps its mode, and a new one is
// private.
func writeProfileFile(path string, data []byte) error {
	mode := os.FileMode(0o600)
	if _, err := os.Lstat(path); err == nil {
		if path, err = filepath.EvalSymlinks(path); err != nil {
			return err
		}
		info, err := os.Stat(path)
		if err != nil {
			return err
		}
		mode = info.Mode().Perm()
	} else if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	return layout.WriteFileAtomic(path, data, mode)
}

// cloudTables is the text for the clusters, with the provider and the group they
// need where the file has none yet for this cloud and account.
func cloudTables(set *profile.Set, path string, o cloudArgs, clusters []cloud.Cluster, names map[string]string) string {
	cl := o.cloud
	name, label := cl.Name, cl.Label
	if o.access.Account != "" {
		name, label = fitName(cl.Name+"-"+o.access.Account, ""), cl.Label+", "+o.access.Account
	}
	var b strings.Builder
	provider, group := cloudHome(set, path, cl, o.access)
	if provider == "" {
		provider = freeTable(name, func(n string) bool { return set.Providers[n] == nil && set.Groups[n] == nil })
		keys := [][2]string{{"kind", quote(cl.Kind)}}
		if o.access.Account != "" {
			keys = append(keys, [2]string{"account", quote(o.access.Account)})
		}
		if o.access.Auth != "" {
			keys = append(keys, [2]string{"auth", quote(o.access.Auth)})
		}
		writeTable(&b, "provider", provider, "", keys)
	}
	if group == "" {
		group = freeTable(provider, func(n string) bool { return set.Groups[n] == nil })
		writeTable(&b, "group", group, "", [][2]string{{"label", quote(label)}, {"color", quote(cl.Color)}, {"provider", quote(provider)}})
	}
	for _, c := range clusters {
		keys := [][2]string{{"group", quote(group)}, {"site", quote(c.Region)}, {"id", quote(c.ID)}}
		if c.Endpoint != "" {
			keys = append(keys, [2]string{"endpoint", quote(c.Endpoint)})
		}
		if o.readonly {
			keys = append(keys, [2]string{"readonly", "true"})
		}
		comment := ""
		if names[c.ID] != c.Name {
			comment = quote(c.Name) + " in " + cl.Title
		}
		writeTable(&b, "cluster", names[c.ID], comment, keys)
	}
	return b.String()
}

// cloudHome finds where the file at path keeps this account's clusters: its
// provider for the cloud and the account, and the first group that uses it.
func cloudHome(set *profile.Set, path string, cl *cloud.Cloud, access cloud.Access) (provider, group string) {
	for _, n := range sortedKeys(set.Providers) {
		if p := set.Providers[n]; p.Source != path || p.Cloud() != cl || p.Access() != access {
			continue
		}
		for _, g := range set.GroupNames() {
			if set.Groups[g].Source == path && set.Groups[g].Provider == n {
				return n, g
			}
		}
		provider = n
	}
	return provider, ""
}

// freeTable is name, or the first of name-2, name-3 and so on that is free.
func freeTable(name string, free func(string) bool) string {
	n := name
	for i := 2; !free(n); i++ {
		n = fmt.Sprintf("%s-%d", name, i)
	}
	return n
}

// writeTable writes [kind.name] and its keys, whose values are TOML already,
// after a blank line, the equals signs in a column.
func writeTable(b *strings.Builder, kind, name, comment string, keys [][2]string) {
	if strings.Contains(name, ".") {
		name = quote(name) // a dot in a bare key would make a table within a table
	}
	b.WriteString("\n")
	if comment != "" {
		fmt.Fprintf(b, "# %s\n", comment)
	}
	fmt.Fprintf(b, "[%s.%s]\n", kind, name)
	width := 0
	for _, k := range keys {
		width = max(width, len(k[0]))
	}
	for _, k := range keys {
		fmt.Fprintf(b, "%-*s = %s\n", width, k[0], k[1])
	}
}

// quote is s as a TOML string on one line.
func quote(s string) string {
	var b strings.Builder
	b.WriteByte('"')
	for _, r := range s {
		switch {
		case r == '"' || r == '\\':
			b.WriteByte('\\')
			b.WriteRune(r)
		case unprintable(r):
			fmt.Fprintf(&b, "\\U%08X", r)
		default:
			b.WriteRune(r)
		}
	}
	b.WriteByte('"')
	return b.String()
}
