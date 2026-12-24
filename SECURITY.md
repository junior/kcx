# Security

kcx handles the files that hold your cluster credentials. Please report
anything that could expose them, or let a read-only shell change a cluster or
read its Secrets, privately, through GitHub's private vulnerability reporting on
this repository: https://github.com/junior/kcx/security/advisories/new ("Report a
vulnerability" under the Security tab). Do not open a public issue for it. You
should hear back within a week, and a fix ships with an advisory that credits
you if you wish.

## What kcx promises

- A context switch writes only the state file (`~/.kube/config`); a file that
  holds credentials is rewritten only when its own content changes (import,
  rename, a namespace set on its context).
- Directories are created 0700 and files 0600.
- A secret handed to a fetch provider travels through a pipe from the secret
  provider's standard output to the fetch command's standard input: never a
  command-line argument, never an environment variable, never printed.
- `kcx cloud`, and a fetch from a cloud, run the cloud's own command line with
  the sign-in it has, and no shell between. (On Windows `az` and `gcloud` are
  scripts of cmd.exe: there kcx quotes what cmd.exe would act on.) kcx reads no
  cloud credentials and stores none: the profile file it writes holds each
  cluster's id, name and region, and which account the tool is to use. An id, an
  account, a region and a project are checked before they become part of a command.
- What a cloud cluster's kubeconfig holds is the cloud's choice. For EKS, GKE and
  OKE, and for AKS with Entra ID, it is the command that gets a token with the
  tool's sign-in. For AKS without Entra ID it is a client certificate and its key,
  which outlive the sign-in. Google's plugin keeps its token in a private file
  beside the first kubeconfig: in `~/.kube`, or, in a kcx shell and under `kcx run`,
  in a directory that kcx removes at the end.
- The read-only shell (`kcx -r`, and `kcx run` or `kcx shell` on a read-only
  group) reaches the cluster through a local proxy that refuses, before
  anything leaves the machine, every request other than GET, HEAD and OPTIONS,
  the protocol upgrades that start exec, attach, port-forward and cp, the
  `proxy` subresource of pods, services and nodes, server-side dry runs,
  impersonation, and reads of Secrets unless it was started with `--secrets`
  (kcx 2.3.0 and earlier let those through); it allows the authorization and
  authentication review requests. Other reads pass, and with them a key that is
  kept in a ConfigMap, in a pod's environment or in a log, or that an API beside
  Kubernetes' own gives out (Rancher's `/v1` is covered, its older `/v3` is not).
- That proxy listens on 127.0.0.1, speaks TLS with a certificate made for the
  session, and answers only requests addressed to it that carry the session's
  token, which only the shell's kubeconfig holds, in a file only you can read:
  another user of the machine, or a web page that rebinds a name to 127.0.0.1,
  cannot use it. It is accident-proof, not adversary-proof: anything running as
  you can still read your kubeconfig files and bypass it with `--kubeconfig`.
- kcx add says when an imported kubeconfig reaches its cluster over plain
  http or without TLS verification, or logs in by running a program, and kcx
  doctor notes the same for every file it manages. Names and addresses read
  from kubeconfig files, and what a cloud's tool answers, reach the terminal
  with control characters escaped or left out.
- Release binaries are built from a signed tag by GitHub Actions, carry GitHub
  artifact attestations and an SBOM, and the macOS binaries are signed and
  notarised when the release has the certificates. From 2.2.0 on a release is
  immutable once published; release tags cannot be moved or deleted, and the
  workflows run only actions pinned to a commit.

## Supported versions

The current minor release line receives fixes. Older releases do not.
