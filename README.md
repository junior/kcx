# kcx

[![CI](https://github.com/junior/kcx/actions/workflows/ci.yml/badge.svg)](https://github.com/junior/kcx/actions/workflows/ci.yml)
[![Release](https://img.shields.io/github/v/release/junior/kcx)](https://github.com/junior/kcx/releases/latest)
[![OpenSSF Scorecard](https://api.scorecard.dev/projects/github.com/junior/kcx/badge)](https://scorecard.dev/viewer/?uri=github.com/junior/kcx)

One kubeconfig file per cluster, and the tools to use them: a context and
namespace switcher, cluster profiles that fetch a kubeconfig by short name
through your platform's own command with a brokered secret, a list of your
cloud account's clusters to pick from (EKS, AKS, GKE and OKE), a read-only shell
for AI tools, and temp kind clusters on any Docker engine.

![Terminal demo](.github/demo.gif)

The recording runs the example profile against a kind cluster, with two small
scripts standing in for the platform's command and its secret provider; every
name in it is made up. The prompt is Powerlevel10k in its pure style, with the
current cluster added in its group's colour. [.github/demo.tape](.github/demo.tape)
and [.github/demo-setup.sh](.github/demo-setup.sh) regenerate it.

**Status: released.** 2.0.0 is the Go rewrite of a bash tool that lived in the
author's dotfiles. Each release carries binaries for macOS, Linux and Windows on
amd64 and arm64, with an SBOM per archive, cosign-signed checksums and GitHub
build provenance. Install it with Homebrew, built from source
(`brew install junior/tap/kcx`), with mise from the release
(`mise use -g github:junior/kcx@latest`, which verifies the attestation), with
Go (`go install github.com/junior/kcx/v2/cmd/kcx@latest`, from 2.2.0 on), or
take an archive from the release page. Notarised macOS binaries come later.

## Why

When every tool merges into `~/.kube/config`, importing one cluster can
overwrite another one's credentials, two clusters can share a user entry, and
a context switch rewrites the file that holds every token. kcx keeps one file
per cluster, writes a switch into a state file that holds nothing else, and
never rewrites a credential file except when its own content changes.

## The layout

| path | holds |
| --- | --- |
| `~/.kube/config` | the current context, and nothing else of kcx's. kubectl writes `current-context` into the first file of `KUBECONFIG`, so this one comes first and a switch never rewrites a file that holds credentials. A tool that writes "the default kubeconfig" lands here too; `kcx adopt` moves it into a file of its own |
| `~/.kube/configs/NAME.yaml` | one permanent cluster: its cluster, user and context, named after the file by default |
| `~/.kube/temp/NAME@ENGINE.yaml` | one temp kind cluster, `ENGINE` being the Docker context it runs on; deleted with the cluster |

`KUBECONFIG` lists them in that order. `eval "$(kcx init zsh)"` (or `bash`)
keeps it current in every shell without running kcx, installs completion, and
leaves a `KUBECONFIG` you set on purpose alone. `kcx env` prints the export
line for anything else.

In PowerShell, on Windows or anywhere, `kcx init pwsh | Out-String |
Invoke-Expression` in your profile does the same before each prompt. It wraps
the prompt function in place, so load it after a prompt theme's own init
(oh-my-posh, starship); the theme still sees the last command's status.
`kcx env pwsh` prints `$env:` assignments.

## Commands

```
kcx                         pick a context (fzf, or a numbered menu without it); the
                            top line browses your profiles
kcx NAME                    switch; fetch first when NAME is only in a profile or its
                            credentials no longer work (--refresh forces)
kcx -  |  kcx -c            previous context  |  current context
kcx --unset                 no current context; kcx - brings it back
kcx ns [NAME|-|-c|--unset]  namespace: switch, go back, print, unset; a picker without arguments
kcx ls [-q] [--group G] [PATTERN]
                            every context, where its file lives, its server, and what
                            kubectl would quietly get wrong; filtered by group or name
kcx run NAME [-n NS] -- CMD one command against one cluster, the shared context untouched
kcx shell [NAME] [-n NS]    a shell of its own: switches and namespaces inside stay inside
kcx -r [NAME] [-- CMD]      a read-only shell, or one read-only command
kcx fetch NAME... | --all | --group G | --missing
kcx add | rm | mv | adopt   permanent clusters: import, Trash, rename, adopt
kcx temp create|ls|rm|prune|add      temp kind clusters
kcx profile ls|check        the clusters your profiles know
kcx cloud aws|azure|gcp|oci [NAME|ID...]
                            list the clusters of your account there (EKS, AKS, GKE, OKE),
                            and add the ones you mark, or name, to your profiles
kcx secret status|refresh|forget     talk to a secret provider; never prints a secret
kcx init | completion zsh|bash       shell integration
kcx doctor [--fix]          check the layout, the files, the settings and the profiles;
                            --fix repairs modes and stray current contexts
```

`kcx -h` has the details. kubectx's and kubens's long spellings work as well:
`--current`, `--readonly`, `--shell` (`-s`), `-V`.

## Profiles: bring your own cluster list

A profile is yours: which clusters exist, how each is fetched, which group and
site it belongs to, its short names. kcx ships none;
[examples/profiles/acme.toml](examples/profiles/acme.toml) shows the shape.
Profiles live in `~/.config/kcx/profiles/*.toml` (or wherever `KCX_PROFILES`
points), are merged in order, and a name defined twice is an error.

```toml
[provider.acme]
command  = ["acme", "get-kubeconfig", "{host}", "-u", "{user}", "-c", "{out}"]
secret   = "acme-secret"
host     = "{name}.k8s.acme.example"
user     = ["{env.ACME_USER}", "{env.USER}"]
rejected = "401|access_denied"

[group.production]
label    = "Production"
provider = "acme"
color    = "red"
readonly = true

[cluster.prod1]
group = "production"
site  = "Austin"
```

`kcx prod1` then fetches `prod1` through the command, imports the result as
`~/.kube/configs/prod1.yaml` with its entries named `prod1`, and switches to it.
`host` and `user` may be lists: the first entry that renders to something wins,
and an entry that names an unset or empty variable is skipped, so
`"svc-{env.USER}"` without `USER` is never the user `svc-`; with no entry left,
the fetch stops before anything runs and names the variables (`-u` still names
the user). A provider's `context_name = "{user}@{name}"` keeps the
`user@cluster` shape some platforms use; `kcx add --keep-names` imports a cloud
CLI's kubeconfig with the names the cloud gave it. The file is always
`NAME.yaml`, and `kcx NAME` resolves by file first.

`kcx` alone opens the picker over your contexts, and its top line browses the
profiles the way they are organised: group, then site, then cluster, in the
order the files list them (file by file, as their names sort), with a check
mark on the clusters that have a file and a star on the current one. The
contexts below the top line come in the same order: the profile clusters that
have a file, group by group and site by site, then every other context, file
by file as `KUBECONFIG` lists them. `kcx shell` and `kcx -r` without a name
offer the same list. A group's
`label` is what the picker shows for it, its `color` paints its rows (red,
green, yellow, blue, magenta, cyan or white; `NO_COLOR` turns that off), and a
site is any text. In the browse, ESC steps back and q quits. `kcx profile ls`
lists the same clusters as a table, in the same colours when its output is a
terminal.

Without fzf on `PATH`, or with `picker = "plain"` in the settings, every picker
(the context picker and its browse, `kcx ns`, `kcx shell` and `kcx -r` without
a name, the temp cluster wizard) is a numbered menu instead: the same rows,
numbered, and a question read from the terminal, as fzf reads its keys. A
number picks; Enter steps back, or cancels at the first step; q quits the
browse; anything else asks again.

### Clusters from a cloud

`kcx cloud aws` asks Amazon for the clusters (EKS) of your account, in every
region it uses. Mark the ones you want, with TAB in fzf or by number in the menu,
and kcx adds them to your profiles. Or name them, as `kcx cloud aws web`, by the
cluster's name or its id; an id works for an account that may not list, too.
`--all` takes every cluster kcx does not have, `--readonly` adds clusters that are
read-only by default, and `--dry-run` prints what it would add. Without a name, and
without a terminal to ask on, kcx prints the list and changes nothing.

| Command | Clusters | Through | Where it looks |
| --- | --- | --- | --- |
| `kcx cloud aws` | Amazon's EKS | `aws` | every region the account uses; `--region us-east-1` for one |
| `kcx cloud azure` | Azure's AKS | `az` | every enabled subscription; `--subscription NAME` for one |
| `kcx cloud gcp` | Google's GKE | `gcloud` | gcloud's current project; `--project ID` for another |
| `kcx cloud oci` | Oracle's OKE | `oci` | every region the account uses, and every compartment it may see; `--region us-ashburn-1` for one |

`--region`, `--subscription` and `--project` can be given again, for more than one.

From the install to the switch, in each cloud:

```
# Amazon EKS
brew install awscli
aws login                               # or aws sso login, or aws configure
kcx cloud aws                           # TAB marks clusters, Enter adds them
kcx web                                 # switches to one, fetched the first time

# Azure AKS
brew install azure-cli Azure/kubelogin/kubelogin
az login
kcx cloud azure
kcx web

# Google GKE
brew install --cask gcloud-cli
gcloud components install gke-gcloud-auth-plugin
gcloud auth login
kcx cloud gcp --project my-project
kcx web

# Oracle OKE
brew install oci-cli
oci setup bootstrap                     # makes an API key, through your browser
kcx cloud oci
kcx web
```

**[docs/clouds.md](docs/clouds.md) has a short video of each**, with sample clusters,
and what trips people up: a sign-in that needs one thing more, a cluster that does not
let you in, several accounts. It also shows a cloud that kcx has no command for, Better
Stack, through [a profile](examples/profiles/betterstack.toml): any command that writes
a kubeconfig will do.

The parts for Amazon, Azure and Google are new: they are tested with the real `aws`,
`az` and `gcloud`, but against stand-ins for the clouds, and not yet with real
clusters.

The clusters go to `cloud.toml` in your profiles directory, the one profile file kcx
writes:

```toml
[provider.aws]
kind = "eks"

[group.aws]
label    = "AWS (EKS)"
color    = "yellow"
provider = "aws"

[cluster.web]
group = "aws"
site  = "us-east-1"
id    = "arn:aws:eks:us-east-1:111122223333:cluster/web"
```

From there each is a profile cluster like any other: `kcx web` fetches it the first
time and switches to it. The file is yours to edit: another name, an alias,
`readonly = true`. kcx only adds to its end, knows a cluster by its id, and takes
none out: one the cloud no longer lists is named, and stays until you remove it.
Where a name is taken, or clusters share it, kcx adds what tells them apart: the
region (`web-us-east-1`), the resource group or the project.

The work is done by the cloud's own command line, with the sign-in it has; kcx reads
no cloud credentials and stores none. `--account` names one of several sign-ins, and
kcx keeps it in the provider and in the kubeconfig, so that kubectl signs in as the
account that listed the cluster.

Such a cluster can be written by hand, too, in any profile file. A provider of the
kind `eks`, `aks`, `gke` or `oke` needs no command, and may name an `account` (not
`aks`) and an `auth` (only `oke`). Its clusters take an `id`, and an `endpoint` when it
is not the public one: `private` or `dns` for `gke`, and `private`, `vcn-hostname` or
`legacy` for `oke`.

kcx before 2.3.0 does not know these keys, and a profile file it cannot read
stops all of them: where machines share their profiles, update kcx on each
before the first `kcx cloud`.

### Secret providers

A provider command that needs a password gets it on standard input from a
secret provider: any program with four verbs, `get` (writes the secret to
standard output, which must be a pipe), `refresh` (asks you and stores it),
`forget`, `status`. The secret travels from `get` to the command through a pipe
and is never an argument, an environment variable or a string kcx keeps. The
`forget` that follows a refusal runs with `KCX_SECRET_REJECTED=1` in its
environment, so a provider can tell a refused secret from a plain forget. Two
providers are built in: `prompt` (asks at every fetch, caches nothing) and
`env:VAR`.

On Windows a provider can be a PowerShell script: a `secret` ending in `.ps1`,
named by an absolute path, by `~\...`, or by a file name in a `PATH`
directory. kcx runs it with Windows PowerShell by its absolute path, never one
found on `PATH` (`powershell = "pwsh"` in the settings for PowerShell 7), as
`-NoLogo -NoProfile -NonInteractive -File SCRIPT VERB`; `refresh` runs without
`-NonInteractive`, on the console. kcx passes no execution policy: the
machine's applies.

A provider that cannot run on a machine at all, a script that a locked-down
PowerShell refuses for one, says so by exiting 3. kcx then lets the fetch
command ask for the secret itself: the command gets the terminal as its
standard input, nothing piped and no timeout, and after a refusal it may ask
once more. With no one at a terminal, nothing runs.

The lockout policy is an invariant: a refused secret is forgotten; if you are
there, kcx asks once and retries once; a second refusal, or no one to ask,
stops it; the first refusal during `kcx fetch --all` aborts the rest. Two bad
logins at most, so an automated run can never lock an account. A run asks for
a provider's secret once: after a refresh that failed, the rest of the run's
clusters for that provider fail at once instead of asking again.

## Read-only, for AI tools and for yourself

`kcx -r NAME -- CMD` runs a command, and `kcx -r NAME` opens a shell, whose
`KUBECONFIG` holds none of the cluster's credentials and points at a local
proxy. The proxy refuses, before anything leaves the machine: protocol
upgrades (exec, attach, port-forward, cp), the `proxy` subresource of pods,
services and nodes, impersonation (`--as`), every method but GET, HEAD and
OPTIONS, and reads of Secrets. kubectl shows a refusal as an error naming kcx.
It allows the authorization and authentication reviews, so `kubectl auth can-i`
works, but that answers for your sign-in: it may say yes to what kcx refuses.
The proxy speaks TLS and answers only requests that carry a token made for the
session, which only that `KUBECONFIG`, a file only you can read, holds: on a
shared machine, another user cannot borrow it. A group with `readonly = true`
makes `kcx run` use the proxy unless `--rw`. Accident-proof, not
adversary-proof: anything running as you can read the real files and bypass it
with `--kubeconfig`.

A Secret may hold a key that works without kcx, to a database, to another
service or to the cluster itself. When you do want them read, say `--secrets`:
`kcx -r NAME --secrets`, and the same on `kcx run` and `kcx shell`. `helm list`
needs it, as Helm keeps its releases in Secrets. kcx 2.3.0 and earlier let every
read of a Secret through.

This guards the Secrets of Kubernetes, not every key: one written in a ConfigMap,
in a pod's environment or in a log can still be read. kcx knows a Secret by its
address, in Kubernetes' API and in Rancher's `/v1`, and not in other APIs that a
server may add, such as Rancher's older `/v3`.

It holds best for a tool that you start yourself, in the shell of `kcx -r NAME` or
as the command of `kcx -r NAME -- TOOL`: kcx starts nothing else in there, so the
tool cannot just add `--secrets`. A tool that types the kcx command itself can. The
firm limit, for both, is a sign-in that may not read Secrets, such as one with
Kubernetes' own `view` role.

## One shell, one cluster

Every shell shares one current context, so a switch made in one terminal points
kubectl in all the others at another cluster. `kcx shell NAME` opens a shell of
its own instead: a private kubeconfig comes first in its `KUBECONFIG`, holding
a copy of each context (names only, never credentials) and the shell's current
one. `kcx NAME`, `kcx -`, `kcx ns`, the picker and kubectl's own `config
use-context` or `set-context` inside it change that file and nothing else; the
prompt and `kcx -c` show the shell's context; `exit` drops it all. A cluster
that is read-only by default opens a read-only shell unless `--rw`. A shell
another tool's startup file has pointed elsewhere gets its own `KUBECONFIG`
back at the first prompt.

## Agents

Agents name the cluster per command, `kubectl --context NAME` or `kcx run NAME
-- CMD`, and use `kcx -r NAME -- CMD` for anything that only reads. A switch or
a namespace change inside `kcx run` stays inside it. `--secrets` and `--rw` are
for a person to decide: an agent adds them only when it is told to.

## Windows

kcx runs on Windows, amd64 and arm64, as it does on macOS and Linux, and CI
runs its tests and a PowerShell end to end there. Its home is kubectl's:
`%USERPROFILE%` unless `HOME` is set (client-go's rule), so `~/.kube` above is
`%USERPROFILE%\.kube`, and `KUBECONFIG` is separated by `;`. `kcx rm` moves a
file to the Recycle Bin, and so does `kcx add -f` with the file it replaces;
where the file's drive has no Recycle Bin (a network drive, a removable or
`subst` drive, or the bin turned off), Windows would delete it for good, so
kcx refuses and names the file. `kcx shell` and the read-only shell start
`SHELL` when it is set, else PowerShell 7, else Windows PowerShell, else
`cmd.exe`. Prompts for a secret or a name read the console, and so does the
numbered menu that stands in for fzf when `fzf.exe` is not on `PATH`. A fetch
command is a program, as elsewhere (a PowerShell script runs as
`powershell.exe -File SCRIPT`, by full command line); a secret provider may be
a PowerShell script itself (see Secret providers). Windows has no file modes
for kcx to set: your profile directory's permissions keep `~/.kube` private,
and `kcx doctor` does not check modes there.

## Settings

`~/.config/kcx/config.toml`, all optional:

```toml
[settings]
lab_node     = false   # true: refuse permanent credentials on this machine
secret_cache = true    # false: forget a cached secret after every fetch (shared hosts)
probe        = true    # false: no authenticated check before switching to a profile cluster
picker       = "fzf"   # or "plain": the numbered menu, fzf or not
trash        = "auto"  # or "none": kcx rm and kcx add -f refuse, naming the file
powershell   = "windows" # or "pwsh", or an absolute path: what runs a .ps1 secret provider
```

## Building and testing

Go 1.26 or later. `go build ./cmd/kcx`; `go test ./...`. The tests run in
sandbox home directories and never touch yours. The shell snippets are tested
in bash 3.2, bash 5 and zsh, and the PowerShell one in pwsh, when those shells
are present. CI runs the suite on Linux, macOS and Windows; the fuzz tests run
on their seeds there, and `go test -fuzz FuzzCheck ./internal/proxy` explores
further. [CONTRIBUTING.md](CONTRIBUTING.md) has the rest.

## Security

See [SECURITY.md](SECURITY.md) for what kcx promises and how to report a
problem.

## License

MIT.
