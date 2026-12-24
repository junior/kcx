# Changelog

All notable changes to kcx. The format follows Keep a Changelog; versions
follow Semantic Versioning. kcx 1.0.0 was a bash script shipped in the
author's dotfiles; 2.0.0 is its rewrite in Go, in this repository.

## 2.4.0 (2026-12-24)

### Added

- An example profile for a cloud that kcx has no command for: Better Stack's managed
  Kubernetes, in `examples/profiles/betterstack.toml`.
- `docs/clouds.md` goes through each cloud, from the install to the first `kubectl`,
  with a short video of each and what trips people up. What the README said of each
  cloud's sign-in is there now.
- Completion offers the options of `kcx run`, `kcx shell` and `kcx -r` after the name.

### Changed

- The read-only shell (`kcx -r`, and `kcx run` or `kcx shell` on a cluster that is
  read-only by default) refuses to read Secrets, which it let through before: one may
  hold a key that works without kcx. `--secrets`, on all three, lets them be read;
  `helm list` needs it, as Helm keeps its releases in Secrets.

## 2.3.0 (2026-12-23)

### Added

- `kcx cloud oci` lists the clusters of an Oracle Cloud account (OKE), in every
  region it uses and every compartment it may see, and adds the ones you mark,
  or name, to `cloud.toml` in the profiles directory. Each is then a profile
  cluster, fetched at its first use. The work is done by Oracle's own `oci`
  with the sign-in it has, an API key or a browser session; kcx reads and stores
  no cloud credentials. `--all`, `--region`, `--account`, `--auth`, `--readonly`
  and `--dry-run` are its options, and `kcx cloud` alone shows the clouds kcx
  knows. kcx before 2.3.0 cannot read `cloud.toml` and then loads no profile at
  all, so update it first on every machine that shares your profiles. `cloud`
  is a command from now on: a cluster of exactly that name needs another
  (`kcx mv cloud NEW`).
- `kcx cloud aws` does the same for Amazon's EKS, through `aws`, in every region
  the account uses. A cluster's id is its ARN, and kcx refuses a kubeconfig that
  `aws` wrote for a cluster of the same name in another account.
- `kcx cloud azure` does the same for Azure's AKS, through `az`, in every enabled
  subscription it is signed in to; `--subscription` names one. Where a cluster
  takes sign-ins of Entra ID and Azure's `kubelogin` is missing, the fetch says so.
- `kcx cloud gcp` does the same for Google's GKE, through `gcloud`, in its current
  project; `--project` names others. With `--account` kubectl signs in as that
  account too, whichever is active in `gcloud` by then. The fetch says when the
  `gke-gcloud-auth-plugin` that kubectl needs is missing.
- The parts for Amazon, Azure and Google are tested with the real `aws`, `az` and
  `gcloud` against stand-ins for the clouds' own APIs, and not yet with real
  clusters.
- In a profile, a provider of the kind `eks`, `aks`, `gke` or `oke` needs no
  command: its clusters name an `id`, and the provider an `account` when the tool
  is not to use its own default. A cluster in Google Cloud or Oracle Cloud takes an
  `endpoint` when it is not the public one, and a provider for Oracle Cloud an
  `auth`.
- `{id}` and `{site}` in a provider's templates, from the cluster's own keys.

### Changed

- client-go and apimachinery 0.37.3, golang.org/x/sys 0.51.0 and
  golang.org/x/term 0.49.0.

### Fixed

- The line that says what is fetched leaves out a host or a user that the
  provider does not name, where it read `fetching eks-lab (, user )`.
- A cluster's alias uses the file the cluster already has. kcx looked for a
  file or a context with the alias's own name, found none, and fetched the
  cluster again on every `kcx ALIAS`, `kcx run`, `kcx -r` and `kcx shell`,
  with a login each time where the provider has a secret.

### Security

- Go 1.27.5 and golang.org/x/net 0.64.0, for GO-2026-7037, GO-2026-7038,
  GO-2026-7051 and GO-2026-7052, where crafted HTTP or JSON input takes too
  much CPU or memory, and GO-2026-7049, where the HTTP/2 connection to an HTTPS
  proxy is pooled under the target's name. govulncheck traces paths from kcx
  into the affected code.

## 2.3.0-rc.1 (2026-12-23)

The candidate for 2.3.0. New is `kcx cloud`, which lists the clusters of an
account at Oracle Cloud (OKE), Amazon (EKS), Azure (AKS) or Google Cloud (GKE)
and adds the ones you pick. The parts for Amazon, Azure and Google are not yet
tested with real clusters. This release also tries newer versions of the tools
that build and sign one.

## 2.2.5 (2026-11-11)

### Changed

- The picker lists the profile clusters first, in the order the browse shows
  them: group by group, site by site within a group, and cluster by cluster
  within a site, as the profiles list them. Before, it listed the contexts
  file by file as the file names sort, so the clusters of different groups
  were mixed (`a2-np.yaml` sorts before `a2.yaml`). Every other context
  follows, file by file as `KUBECONFIG` lists them. `kcx shell` and `kcx -r`
  without a name offer the same list.
- client-go and apimachinery 0.37.2.

### Security

- Go 1.27.4, for GO-2026-6859: an HTTP/1 server that uses MaxBytesReader can
  crash. kcx never calls MaxBytesReader, though govulncheck traces paths into
  the affected code.
- The release signs and notarises the macOS binaries only when all five
  Apple secrets are set, and stops at its first step when only some of them
  are.

## 2.2.5-rc.1 (2026-11-09)

The candidate for 2.2.5, with client-go and apimachinery 0.37.2. Its release
signs and notarises the macOS binaries only when all five Apple secrets are
set, and stops at its first step when only some of them are.

## 2.2.4 (2026-11-01)

### Fixed

- `trash = "none"` in the settings is honoured. kcx accepted the setting and
  then moved files to the Trash anyway. Now `kcx rm` refuses, naming the
  file, and `kcx add -f` refuses to replace an existing file, before anything
  is written; neither moves nor deletes a file. Adding a new name works as
  before. `kcx doctor` shows the setting with the others.

## 2.2.3 (2026-10-31)

### Added

- A numbered menu stands in for fzf. Without fzf on `PATH`, or with
  `picker = "plain"` in the settings (which until now only turned fzf off),
  every picker shows its rows numbered and asks on the terminal, the console
  on Windows: `kcx` and its profile browse, `kcx ns`, `kcx shell` and `kcx -r`
  without a name, and the temp cluster wizard. A number picks; Enter steps
  back, or cancels at the first step; q, or the end of the input (Ctrl-D),
  quits the browse and cancels the other pickers; anything else asks again.
  Before, `kcx` without fzf printed the list of contexts (so neither the
  browse nor the wizard could be reached), `kcx shell` and `kcx -r` without
  a name asked for one, and `kcx ns` printed the namespaces. `kcx doctor` now
  says the pickers are menus where fzf is missing.

### Changed

- A `host` or `user` template that names an unset or empty environment
  variable no longer renders without it: an entry of the list that names one
  is skipped. So `["{env.ACME_USER}", "svc-{env.USER}"]` with neither
  variable set stops the fetch, before the secret provider or the command
  runs, with an error naming `ACME_USER` and `USER`; before, kcx tried to log
  in as `svc-`, which on a machine without `USER` (Windows sets `USERNAME`)
  meant a wrong account and refused logins. `-u` still names the user. A
  profile that relied on an unset variable rendering as nothing needs that
  entry rewritten.

### Fixed

- Windows: `kcx rm`, and `kcx add -f` with the file it replaces, no longer
  delete a file for good where its drive has no Recycle Bin. The shell's
  delete, asked to use the Recycle Bin, deletes outright on a network drive
  (a home folder on a share), a removable or `subst` drive, or where the bin
  is turned off for the drive or by policy, and says nothing. kcx now checks
  each file's drive first and refuses, naming the file, before anything
  moves.
- Windows: Ctrl-C in fzf cancels the pick, as ESC does. The console sends
  Ctrl-C to every program on it, kcx included, which ended there with
  Windows' Ctrl-C status before fzf's own exit could say the pick was
  cancelled. kcx now waits for fzf, and also takes that status from fzf as
  a cancel.

## 2.2.2 (2026-10-29)

### Added

- After the fetch command refuses a secret, kcx runs the provider's `forget`
  with `KCX_SECRET_REJECTED=1` in its environment, on that call only, so a
  provider can tell a refused secret from a plain forget and, for one, refuse
  to hand the same secret back. Every other forget runs without the variable,
  even when the caller's environment has it; a provider that ignores it works
  as before.

## 2.2.1 (2026-10-29)

### Changed

- One refresh per secret provider in a run. After a refresh that failed (no
  answer, or a provider that could not obtain the secret), the rest of `kcx
  fetch --all`, `--group` or `--missing` does not ask again for that
  provider: its remaining clusters fail at once, with a word to run `kcx
  secret refresh`, rather than prompting once per cluster.

## 2.2.0 (2026-10-29)

### Added

- Windows, amd64 and arm64, now works as macOS and Linux do, and CI runs the
  tests and a PowerShell end to end there. kcx follows kubectl's home
  (client-go's rule: HOME when set, else USERPROFILE or HOMEDRIVE and
  HOMEPATH), so both agree on `~/.kube`; `kcx rm` moves a file to the Recycle
  Bin; `kcx shell` and the read-only shell start `SHELL`, else PowerShell 7,
  Windows PowerShell or `cmd.exe`; prompts for a secret or a temp cluster's
  name read the console; a file that another process holds open is replaced
  after a short retry; `kcx doctor` leaves file modes out there.
- PowerShell, on Windows and elsewhere: `kcx init pwsh`, loaded with
  `kcx init pwsh | Out-String | Invoke-Expression`, keeps `KUBECONFIG` in step
  before each prompt and installs completion, as the zsh and bash snippets do.
  It wraps the prompt in place (load it after a prompt theme's own init),
  hands that prompt the last command's `$?` and `$LASTEXITCODE`, and runs
  under Set-StrictMode. `kcx completion pwsh` and `kcx env pwsh` complete the
  set.
- `go install github.com/junior/kcx/v2/cmd/kcx@latest`: the module path is
  now `github.com/junior/kcx/v2`, so Go installs releases from this one on
  (the v2 tags before it remain unusable to Go), and such a build reports its
  module version in `kcx -v`.
- `kcx add` says what an imported kubeconfig does that its owner should
  know: a cluster reached over plain http or without TLS verification, and a
  user that logs in by running a program (named by its command alone). `kcx
  doctor` notes the same for every file it manages.
- A secret provider can be a PowerShell script on Windows: a `secret` ending
  in `.ps1` (an absolute path, `~\...`, or a file name in a PATH directory)
  runs with Windows PowerShell by its absolute path, never one found on PATH,
  as `-NoLogo -NoProfile -NonInteractive -File SCRIPT VERB`; `refresh` runs
  without `-NonInteractive`, on the console. The `powershell` setting picks
  PowerShell 7 (`pwsh`) or an absolute path instead. kcx passes no execution
  policy: the machine's applies.
- A secret provider that cannot run on a machine at all (a script that a
  locked-down PowerShell refuses) exits 3, from any verb. kcx then lets the
  fetch command ask for the secret itself: the terminal is its standard input,
  nothing is piped and no timeout runs, and after a refusal it may ask once
  more, never a third time. With no one at a terminal, nothing runs. `kcx
  secret status` shows such a provider as one that cannot run here.

### Changed

- A fetch's timeout is the command's alone. The secret provider's `get` has a
  bound of its own and a refresh prompt has none, so looking a password up
  for minutes no longer fails the fetch as it is pasted.
- A process that a fetch command leaves behind holding its output (a helper
  it started) no longer keeps kcx waiting: kcx goes on two seconds after the
  command ends or is killed.
- The release build stamps the version as `-X main.version=X.Y.Z`. Packagers
  change the `-X` path; the Homebrew formula moves with this release.

### Security

- The read-only proxy refuses a path with dot segments or doubled slashes,
  which reads one way to it and could read another way behind a load
  balancer that cleans paths in front of the API server.
- Names and addresses read from kubeconfig files reach the terminal with
  control and format characters escaped, in `kcx ls` and in doctor's
  findings: a context named with an escape sequence cannot drive the
  terminal.
- From this release on, a release is immutable once published, release tags
  cannot be moved or deleted, the workflows run only actions pinned to a
  commit, and the release's secrets live in an environment that only release
  tags reach.

## 2.2.0-rc.1 (2026-10-29)

The candidate for 2.2.0, with the same changes. It tried the release's new
protections first: an immutable release, the release environment and a
pinned GoReleaser.

## 2.1.2 (2026-10-29)

### Security

- The read-only proxy (`kcx -r`, and `kcx run` or `kcx shell` on a read-only
  group) answered every request that reached its port on 127.0.0.1. While one
  ran, another user of the same machine could read through it whatever your
  credentials can read, Secrets included, and a web page could try the same by
  rebinding a name of its own to 127.0.0.1. It now speaks TLS, with a
  certificate made for the session by a CA made for the session, and answers
  only requests addressed to 127.0.0.1 or localhost that carry a token made
  for the session, which only the shell's kubeconfig (mode 0600) holds. The
  token stops at the proxy: the API server sees the same credentials as
  before. Every release from 2.0.0 to 2.1.1 is affected: advisory
  GHSA-3ccq-whw3-694h.
- The read-only proxy refuses impersonation (`kubectl --as`, `--as-group`,
  `--as-uid`), which would act as someone else with your credentials. A
  request that brings credentials of its own (`kubectl --token`) is refused
  too, where it used to reach the cluster with them.
- golang.org/x/net 0.62.0, for GO-2026-6866 and GO-2026-6860; govulncheck
  finds no call from kcx into either.

## 2.1.1 (2026-10-27)

### Changed

- `kcx profile ls` paints each cluster's name and group in the group's
  `color`, as the picker already does, when its output is a terminal and
  `NO_COLOR` is not set; into a file or a pipe the table stays plain.

## 2.1.0 (2026-10-26)

### Added

- `kcx shell [NAME] [-n NS] [--rw]`: a shell of its own for one cluster. A
  private kubeconfig comes first in its `KUBECONFIG`, holding a copy of every
  context (names only, never credentials) and the shell's current context, so
  `kcx NAME`, `kcx -`, `kcx ns`, the picker, every `--use` and kubectl's own
  `config use-context` and `set-context` inside it change that file and
  nothing else; the previous context and namespaces are the shell's own too.
  NAME resolves as `kcx NAME` does, fetching when the file is missing or the
  login is dead; without NAME, a picker. A cluster that is read-only by
  default opens a read-only shell unless `--rw`.
- The shell integration knows a kcx shell (`KCX_SHELL`, its value tracked by
  `KCX_SHELL_AUTO`, so an older inline copy of the function that knows only
  `KCX_AUTO` leaves it alone), and at the first prompt of a kcx shell, a
  read-only shell or a run puts back that shell's own `KUBECONFIG` when a
  startup file read after the snippet set another. Its prompt hooks now come
  first, so the prompt shows what is current.
- `kcx --unset`: no current context, as kubectx's `-u` does; the context that
  was current becomes the previous one, so `kcx -` brings it back. Long form
  only: `-u` stays the user of a fetch.
- `kcx ns --unset`: the current context sets no namespace any more, so
  kubectl uses default; the old one becomes the previous namespace.
- `kcx ls [--group G] [PATTERN]`: the contexts of a profile group, and names
  that contain PATTERN or, with `*`, `?` or `[`, match it as a glob; with `-q`
  too. `--group` completes the profile's group names, for `fetch` as well.
- kubectx's and kubens's long spellings: `--current` (also for `kcx ns`),
  `--readonly`, `--shell` and `-s`, `-V`.
- `kcx run`, `kcx shell` and `kcx -r` outlive the signals meant for their
  child: Ctrl-C reaches the child from the terminal, a terminate or a hang-up
  (a closed terminal window) is passed on to it, and kcx then removes its
  private files and returns the child's status, 128 plus the signal's number
  when a signal ended it. A signal ignored when kcx started stays ignored.
- `kcx run` exports `KCX_RUN_CONFIG`, its private file: `kcx env` and the
  first-prompt restore give an interactive shell inside a run its kubeconfig
  back, and `ls` there no longer reports the run's copy as a duplicate.

### Fixed

- A read-only shell starts in the context's own namespace, as kubectl would,
  rather than in `default`; `-n` still overrides it.
- `kcx init zsh` sorts the cluster files bytewise, as the Go side does, so
  `kcx doctor` no longer calls `KUBECONFIG` behind the layout under a locale
  that sorts mixed-case names otherwise.

## 2.0.1 (2026-10-26)

### Fixed

- `kcx NAME` fetches again when the probe fails in the credential layer
  itself, not only on a 401: a refresh token the platform has rotated or
  revoked ("failed to refresh token: oauth2: ..."), or a credential plugin that
  failed. Before, such a failure counted as "did not answer the probe" and kcx
  switched anyway, to a context kubectl could not use. When the fetch fails
  too, the error reports both failures. A refresh that works still needs no
  fetch.

## 2.0.0 (2026-10-25)

The first release of the rewrite, after five candidates tested on the author's
Mac, work laptop and lab node; their sections below say what each brought.
Install: `brew install junior/tap/kcx` (built from source), `mise use -g
github:junior/kcx@latest` (the release binary, its attestation verified), or an
archive from the release page.

### Added

- The layout of 1.0: `~/.kube/config` as the state file, one permanent
  cluster per file under `~/.kube/configs`, one temp cluster per file under
  `~/.kube/temp`, `KUBECONFIG` listing them in that order.
- `kcx env`, `kcx -v`, `kcx -h`, and the hidden `__complete` word list the
  shell completions call.
- Contexts: `kcx NAME` (a cluster file, a context, or `kind-NAME`), `kcx -`,
  `kcx -c`, `kcx ls [-q]` with its warnings about what kubectl would quietly
  get wrong (an entry defined twice, a stray current context, files outside
  `KUBECONFIG`). A switch writes the state file and nothing else.
- Permanent clusters: `kcx add NAME FILE|-|-- CMD...` (self-contained import,
  entries renamed to NAME, `--context`, `--server`, `--use`, `-f` with the old
  file going to the Trash), `kcx rm`, `kcx mv`, `kcx adopt`.
- Context and user names from a template (`--context-name '{user}@{name}'`,
  `--user-name`) and `--keep-names` for kubeconfigs a cloud CLI wrote; the
  file name stays the short name and `kcx NAME` resolves by file first.
- The lab-node guard (`lab_node = true` in the settings file, or `KCX_LAB_NODE=1`).
- Machine settings in `~/.config/kcx/config.toml`: `lab_node`, `secret_cache`,
  `probe`, `picker`, `trash`; an unknown key is an error, not a default.
- Profiles in `~/.config/kcx/profiles/*.toml` (`KCX_PROFILES` overrides):
  providers (a command template with `{name}`, `{host}`, `{user}`, `{out}`,
  `{env.VAR}`), groups (provider, label, colour, read-only default) and clusters
  (group, site, aliases, overrides); merged in order, a name defined twice is
  an error; `kcx profile ls|check`.
- `kcx fetch NAME... | --all | --group G | --missing [-u USER] [--use]`: the
  provider command runs with `KUBECONFIG` and `KCX_OUT` pointing at a private
  file and the secret on its standard input, newline-terminated, straight from
  the secret provider's `get` through a pipe; the result is imported as the
  short name; `--all` keeps the current context.
- Secret providers behind one interface, the four verbs `get` (pipe only),
  `refresh`, `forget`, `status`: any program named in a profile (looked up as
  `kcx-secret-NAME`, then `NAME`), plus the built-in `prompt` (asks at every
  fetch, caches nothing) and `env:VAR`. `kcx secret status|refresh|forget`.
- The lockout policy: a refused secret is forgotten; with a human present kcx
  asks once and retries once; a second refusal, or no human, stops; the first
  refusal during `fetch --all` aborts the rest; a network failure keeps the
  cache. Two bad logins at most.
- `kcx NAME` fetches first when NAME is only in a profile, or when a quick
  authenticated probe (GET /version, two seconds) answers 401; `--refresh`
  forces, `--no-probe` or `probe = false` skips the probe; a network failure
  switches anyway and says so. Switching to a read-only cluster warns.
- `kcx ns [NAME|-|-c] [--force]`: the namespace is written into the context's
  own file, as kubectl does; the previous namespace lives in
  `~/.kube/kubens/<context>`, kubens's own file; NAME is checked against the
  cluster unless `--force`; inside a read-only shell `ns` writes the read-only
  kubeconfig.
- `kcx run NAME [-n NS] [--rw] -- CMD...`: a private state file first in
  `KUBECONFIG` holds a shadow of the context (the real cluster and user by
  name, the run's own namespace), so a switch or a namespace change inside the
  command lands there and nowhere else; the child's exit status is kcx's. A
  cluster that is read-only by default runs behind the proxy unless `--rw`.
- `kcx -r [NAME] [-n NS] [-- CMD...]`: the read-only shell and one-shot, now
  an in-process reverse proxy on client-go's transport (exec plugins and OIDC
  included), with no credential copy on disk. Refused before leaving the
  machine: protocol upgrades (exec, attach, port-forward, cp), the `proxy`
  subresource of pods, services and nodes, every method but GET, HEAD and
  OPTIONS; allowed: the authorization and authentication reviews, so
  `kubectl auth can-i` works. Refusals are a Kubernetes Status that kubectl
  renders as an error naming kcx.
- The picker: a bare `kcx` runs fzf over the contexts when fzf is on PATH and
  stdout is a terminal (`picker = "plain"` turns it off); the top line browses
  the profiles the way the clusters are organised, group, then site, then
  cluster, with the fetched ones marked, and fetches or switches; `kcx ns`
  without an argument picks a namespace; `kcx -r` without a name picks a
  context.
- `kcx init zsh|bash` and `kcx completion zsh|bash`: the `KUBECONFIG` rule in
  pure shell (no kcx run per shell start), the guard for `KCX_RO` and
  `KCX_RUN`, a prompt hook that recomputes the variable, and completion over
  kcx's own word list; tested in bash 3.2, bash 5 and zsh.
- `kcx doctor`: permissions, duplicate entries across files, a managed file
  with a current context, files `KUBECONFIG` does not list, the shell's
  `KUBECONFIG`, the settings, the profiles and whether their commands and
  secret providers are on PATH.
- Temp kind clusters, as in 1.0: `kcx temp create NAME [--engine CTX]
  [--config PRESET|FILE] [--use] [-- KIND_ARGS...]` (on a remote engine the
  API server listens on the engine's address on a port kcx picks, with a
  retry on a collision), `kcx temp ls|rm|prune|add`, and the picker's "+ new
  temp cluster" wizard.
- Releases: GoReleaser builds darwin, linux and windows on amd64 and arm64
  plus a macOS universal binary, with checksums, SBOMs, keyless cosign
  signatures, GitHub artifact attestations, and Apple signing and
  notarisation when the release has the certificates.
- Since the first candidate: profiles keep groups and clusters in the order
  written, and a group takes a `label` (what the picker shows) and one of seven
  colour names; the picker shows aligned columns in the groups' colours, the
  browse line first, and the drill-down marks fetched and current clusters,
  ESC stepping back and q quitting; `kcx doctor --fix` repairs modes and a
  cluster file's own current context, and same-cause findings fold into one
  line; `kcx -h` is grouped under headings and coloured on a terminal; `kcx
  ns`, `kcx init` and `kcx completion` work inside a read-only shell.

## 2.0.0-rc.5 (2026-10-25)

### Fixed

- `kcx init` and `kcx completion` work inside a read-only shell. A startup
  file that evaluates `kcx init zsh` runs in that shell too, and the refusal
  it got made Powerlevel10k's instant prompt warn about console output during
  initialisation. The snippet keeps the read-only `KUBECONFIG` on its own.

## 2.0.0-rc.4 (2026-10-25)

Two things the second day of use asked for.

### Changed

- `kcx ns` works inside a read-only shell: the shell's own kubeconfig, which
  holds no credentials, is now writable by its owner, and the namespace change
  stays in the shell. Before, the file's mode refused the write.
- `kcx -h` is grouped under headings and, on a terminal, coloured: headings in
  bold, commands in cyan, options in yellow; plain when `NO_COLOR` is set or
  the output is not a terminal.

## 2.0.0-rc.3 (2026-10-25)

The picker after a day of use beside the tool it replaces, and a doctor that
repairs what it finds. Everything listed under 2.0.0 above is in it.

### Added

- `kcx doctor --fix` repairs the modes of the layout's directories and files
  and unsets a current context a cluster file sets of its own; findings of one
  kind across many files fold into one line.
- A profile group takes a `label`, what the picker shows for it.

### Changed

- Profiles keep groups and clusters in the order written, file by file; the
  picker, `kcx fetch --all`, `--group` and `--missing`, and `kcx profile ls`
  walk them that way.
- The picker shows aligned columns: the browse line first, then each context
  with its group (the label, in the group's colour), its site and a star on
  the current one. The drill-down marks fetched clusters with a check mark,
  names its steps in short headers, and q quits from any step while ESC steps
  back. A group's `color` must be one of red, green, yellow, blue, magenta,
  cyan and white; `NO_COLOR` turns colours off.
- The example profile's clusters are prod1, prod2, prod3, office2-lab and
  office7-lab, at the sites austin, atlanta and bastrop.

## 2.0.0-rc.2 (2026-10-25)

A pre-release for the author's own tests on every kind of machine, through the
channels 2.0.0 will use. Everything listed under 2.0.0 above is in it. (rc.1
was never published: its release job stopped at the cosign step, which now
writes a Sigstore bundle.)
