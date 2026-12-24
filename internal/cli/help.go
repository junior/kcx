package cli

import (
	"os"
	"strings"

	"golang.org/x/term"
)

// usageText is kcx -h. A line without indent is a heading; a line that starts
// with two spaces and "kcx" is a command, its description after two spaces or
// more; a line that starts with six spaces and a dash is an option. The
// colouring below relies on that shape.
const usageText = `kcx - one kubeconfig file per cluster under ~/.kube, and the tools to use them.

Contexts and namespaces
  kcx                         pick a context (fzf, or a numbered menu without it); the
                              top line browses the profiles
  kcx NAME [-u USER]          switch to NAME: a cluster file, a context, kind-NAME, or a
                              profile cluster, fetched first when its file is missing or
                              its credentials no longer work (--refresh: fetch regardless;
                              --no-probe: do not check them)
  kcx -                       switch to the previous context
  kcx -c, --current           print the current context
  kcx --unset                 no current context; the one that was becomes the previous
  kcx ls [-q] [--group G] [PATTERN]
                              every context: where its file lives and its server.
                              -q: names only; --group: the clusters of a profile group;
                              PATTERN: names that contain it, or match it with * ? [ ]
  kcx ns [NAME|-|-c|--unset]  switch the current context's namespace, go back, print it
                              or unset it; without an argument, list the cluster's
                              namespaces (-c is also --current)
      --force                 set it without asking the cluster whether it exists

One cluster per command or per shell, and read-only
  kcx run NAME [-n NS] -- CMD...
                              run one command against NAME, the shared current context
                              untouched: what agents should use. A switch or a namespace
                              change inside stays inside. A cluster that is read-only by
                              default runs behind the read-only proxy unless --rw
  kcx shell [NAME] [-n NS] [--rw]
                              a shell of its own for NAME: kcx NAME, kcx -, kcx ns and
                              kubectl config changes inside it stay inside it, and the
                              other shells keep their context. A cluster that is read-only
                              by default opens a read-only shell unless --rw. Also
                              kcx -s or kcx --shell
  kcx -r [NAME] [-n NS] [-- CMD...]
                              a read-only shell for NAME, or one read-only command: a
                              local proxy refuses writes, exec, attach, port-forward, cp
                              and reads of Secrets before they leave the machine; auth
                              can-i answers for your sign-in, so it may say yes to
                              these. Inside the shell, kcx ns changes the shell's
                              namespace only. Also kcx --readonly
      --secrets               let Secrets be read, too, which helm list needs; also for
                              kcx run and kcx shell, on a cluster that is read-only by
                              default

Profiles: the clusters a machine may fetch
  ~/.config/kcx/profiles/*.toml (KCX_PROFILES overrides), in groups, each through a
  provider command and a secret provider, or a cloud's own tool. kcx ships none;
  kcx profile check validates yours, and kcx cloud writes them for a cloud's clusters.
  kcx fetch NAME...           fetch these clusters' kubeconfigs (a refresh when the file exists)
  kcx fetch --all             every profile cluster that has a file, current context kept
  kcx fetch --group G         every cluster of group G
  kcx fetch --missing         every profile cluster without a file
      -u USER                 the user, instead of the profile's template
      --use                   switch afterwards (one cluster)
  kcx profile ls              the clusters the profiles know, and which are fetched
  kcx profile check           read the profiles and report mistakes
  kcx secret status|refresh|forget [PROVIDER]
                              talk to a secret provider; never prints a secret
  kcx cloud                   the clouds kcx knows, and whether their tools are here
  kcx cloud CLOUD [NAME|ID...]
                              list the cloud's clusters through its own tool, with the
                              sign-in that has, and add the ones you mark, or name, to
                              cloud.toml in the profiles directory; kcx NAME fetches one
                              at its first use. CLOUD is aws (Amazon's EKS), azure
                              (AKS), gcp (Google's GKE) or oci (Oracle's OKE)
      --all                   add every cluster kcx does not have
      --region R              aws, oci: look in this region, not in all of them
      --subscription S        azure: in this subscription, by its name or id
      --project P             gcp: in this project, not in gcloud's current one; it and
                              the two above can be given again
      --account A             a profile of aws's or oci's config file, or an address that
                              gcloud is signed in with
      --auth TYPE             how oci signs in: security_token for a browser session
      --readonly              add them as read-only by default
      --dry-run               print what would be added, and write nothing

Permanent clusters, one file each in ~/.kube/configs
  kcx add NAME FILE           import the kubeconfig in FILE as NAME
  kcx add NAME -              ... read from standard input
  kcx add NAME -- CMD...      run CMD with KUBECONFIG set to a new, empty file and
                              import what it writes there; an argument {} is replaced
                              by that file's path, for tools with a file option
      -f                      replace an existing NAME (the old file goes to the Trash)
      --context CTX           the context to take, when the source holds several
      --server URL            rewrite the cluster's server address
      --use                   switch to NAME afterwards
      --keep-names            keep the context and user names the source gave them
      --context-name T        name the context from a template: {name}, {user}, {cluster}
      --user-name T           name the user from a template
  kcx rm NAME                 move NAME's file to the Trash
  kcx mv OLD NEW              rename a permanent cluster
  kcx adopt CTX [NAME]        move a context another tool wrote into ~/.kube/config
                              into a file of its own

Temp clusters, kind, one file each in ~/.kube/temp
  kcx temp create NAME [--engine DOCKER_CONTEXT] [--config PRESET|FILE] [--use] [-- KIND_ARGS...]
                              DOCKER_CONTEXT: the engine to run on (default: docker's
                              current one); on a remote engine the API server listens
                              on the engine's network address. PRESET: a file in
                              ~/.config/kind; without --config, kind's own one-node
                              cluster. The context is kind-NAME.
  kcx temp ls                 temp clusters, and whether each still exists
  kcx temp rm NAME            delete the cluster and its kubeconfig
  kcx temp prune              delete the kubeconfigs of clusters that are gone
  kcx temp add NAME FILE|-|-- CMD...
                              keep another tool's temp cluster (k3d, minikube) here

Shell and setup
  kcx env [pwsh]              print the KUBECONFIG export line, for shells other than zsh;
                              pwsh prints PowerShell's $env: assignments
  kcx init zsh|bash|pwsh      the shell snippet: eval "$(kcx init zsh)" keeps KUBECONFIG
                              in step and installs completion; in PowerShell,
                              kcx init pwsh | Out-String | Invoke-Expression
  kcx completion zsh|bash|pwsh
                              the completion part alone
  kcx doctor [--fix]          check the layout, the files, the settings, the profiles
                              and the programs kcx relies on; --fix first repairs the
                              modes and a current context a cluster file sets of its own
  kcx -v, -V, --version       version
  kcx -h                      this help (plain when NO_COLOR is set or output is a file)

Agents
  Every shell shares one current context, so a switch in one session points kubectl
  in all the others at another cluster. Name the cluster per command, kubectl
  --context NAME or kcx run NAME -- CMD, and use kcx -r for anything that only reads.
  --secrets and --rw are for a person to decide: add them only when told to.

Examples
  kcx cloud aws
  kcx cloud gcp web --project my-project-123456
  kcx add eks-lab -- aws eks update-kubeconfig --name lab --region us-west-2
  kcx add oke-lab -- oci ce cluster create-kubeconfig --cluster-id ID --file {}
  ssh pi sudo cat /etc/rancher/k3s/k3s.yaml | kcx add pi - --server https://pi.lan:6443
  kcx temp create t1 --engine lab --config calico
  kcx run kind-t1 -- kubectl get nodes
`

// helpText is the usage: coloured when standard output is a terminal and
// NO_COLOR is not set, plain otherwise.
func (a *App) helpText() string {
	if !a.colourful() {
		return usageText
	}
	return colourUsage(usageText)
}

// colourful says standard output is a terminal and NO_COLOR is not set: kcx -h
// and kcx profile ls print in colour then, and plain otherwise.
func (a *App) colourful() bool {
	f, ok := a.stdout.(*os.File)
	return ok && term.IsTerminal(int(f.Fd())) && a.getenv("NO_COLOR") == ""
}

const (
	sgrReset  = "\x1b[0m"
	sgrBold   = "\x1b[1m"
	sgrCyan   = "\x1b[36m"
	sgrYellow = "\x1b[33m"
)

// colourUsage paints the usage by the shape usageText describes: headings bold,
// commands cyan up to their description, options yellow, the rest as it is.
func colourUsage(text string) string {
	lines := strings.Split(text, "\n")
	for i, l := range lines {
		switch {
		case l == "":
		case i == 0:
			lines[i] = sgrBold + "kcx" + sgrReset + strings.TrimPrefix(l, "kcx")
		case !strings.HasPrefix(l, " "):
			lines[i] = sgrBold + l + sgrReset
		case strings.HasPrefix(l, "  kcx "):
			head, rest := splitColumns(l)
			lines[i] = sgrCyan + head + sgrReset + rest
		case strings.HasPrefix(l, "      -"):
			head, rest := splitColumns(l)
			lines[i] = sgrYellow + head + sgrReset + rest
		}
	}
	return strings.Join(lines, "\n")
}

// splitColumns cuts a usage line at the first run of two spaces after its
// indent: the command or option, and the description that follows.
func splitColumns(l string) (string, string) {
	indent := len(l) - len(strings.TrimLeft(l, " "))
	if i := strings.Index(l[indent:], "  "); i >= 0 {
		return l[:indent+i], l[indent+i:]
	}
	return l, ""
}
