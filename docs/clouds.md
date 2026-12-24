# Your cloud's clusters in kcx, step by step

For each cloud: what to install, how to sign in, a short video of the rest, and what
trips people up. The way is the same in all of them. `kcx cloud` lists the clusters of
your account, TAB marks the ones you want, Enter adds them to your profiles, and
`kcx NAME` switches to one, which kcx fetches the first time.

You need kcx 2.3.0 or later, kubectl, and fzf for a list like the one in the videos:
without it, kcx shows a numbered menu.

- [Amazon EKS](#amazon-eks)
- [Azure AKS](#azure-aks)
- [Google GKE](#google-gke)
- [Oracle OKE](#oracle-oke)
- [Better Stack, or another cloud](#better-stack-or-another-cloud)

The videos show kcx itself with sample clusters, not a real cloud: small scripts stand in
for each cloud's command line and for its clusters, and every name is made up
([how they are made](#the-videos)). Under each video is how far that cloud is tested.

The `brew` lines are for Homebrew, on macOS and Linux; the link beside each leads to the
vendor's own installers, for Windows too.

## Amazon EKS

```
brew install awscli         # version 2; for aws login, 2.32 or later
aws login                   # or aws sso login, or aws configure
kcx cloud aws               # list the clusters, mark some, add them
kcx web                     # switch to one of them
```

![kcx cloud aws lists three clusters in two regions; two are marked and added; kcx web fetches one and switches to it; kubectl lists its nodes](../.github/clouds/aws.gif)

*The video shows sample clusters. kcx is tested with the real `aws` against an imitation
of Amazon's API, and not yet with a real EKS cluster.*

- **Install**: Amazon's [aws](https://docs.aws.amazon.com/cli/latest/userguide/getting-started-install.html).
- **`aws login` is refused**: your IAM user or role needs Amazon's
  [`SignInLocalDevelopmentAccess`](https://docs.aws.amazon.com/cli/latest/userguide/cli-configure-sign-in.html)
  policy. With IAM Identity Center, use `aws sso login` instead.
- **kubectl says `You must be logged in to the server (Unauthorized)`**: your sign-in
  works, but the cluster does not know you. Listing a cluster is one permission and using
  it another, which EKS keeps in the cluster's
  [access entries](https://docs.aws.amazon.com/eks/latest/userguide/access-entries.html)
  or, on older clusters, in the `aws-auth` ConfigMap: ask whoever runs the cluster to add
  you.
- **Where kcx looks**: in every region the account uses, or only in those you name with
  `--region`.
- **More than one sign-in**: name the aws profile with `--account NAME`, or in
  `AWS_PROFILE`. But aws takes keys in `AWS_ACCESS_KEY_ID` first, and kubectl does so even
  where `--account` is given: unset them to use a profile.
- **A role that asks for an MFA code**: run `aws sts get-caller-identity --profile NAME`
  in a terminal first; aws keeps the session it gets.

## Azure AKS

```
brew install azure-cli Azure/kubelogin/kubelogin
az login
kcx cloud azure             # list the clusters, mark some, add them
kcx web                     # switch to one of them
```

![kcx cloud azure lists three clusters in two regions; two are marked and added; kcx web fetches one and switches to it; kubectl lists its nodes](../.github/clouds/azure.gif)

*The video shows sample clusters. kcx is tested with the real `az` and `kubelogin` against
an imitation of Azure's API, and not yet with a real AKS cluster.*

- **Install**: Microsoft's [az](https://learn.microsoft.com/en-us/cli/azure/install-azure-cli),
  and its [kubelogin](https://azure.github.io/kubelogin/install.html), which
  `az aks install-cli` installs too. kubectl needs kubelogin for a cluster that signs
  people in with Entra ID. Homebrew's own `kubelogin`, without the `Azure/kubelogin/`
  before it, is another program.
- **Where kcx looks**: in every enabled subscription, or only in those you name with
  `--subscription`. There is no `--account`: a cluster's id names its subscription.
- **A cluster in another tenant**: kubelogin signs in through the subscription that is
  current in az, so run `az account set --subscription NAME` first.
- **A cluster without Entra ID**: its kubeconfig holds a client certificate and the key to
  it, which go on working after you sign out of az.

## Google GKE

```
brew install --cask gcloud-cli
gcloud components install gke-gcloud-auth-plugin
gcloud auth login
kcx cloud gcp --project my-project      # list the clusters, mark some, add them
kcx web                                 # switch to one of them
```

![kcx cloud gcp lists three clusters of a project; two are marked and added; kcx web fetches one and switches to it; kubectl lists its nodes](../.github/clouds/gcp.gif)

*The video shows sample clusters. kcx is tested with the real `gcloud` and its plugin
against an imitation of Google's API, and not yet with a real GKE cluster.*

- **Install**: Google's [gcloud](https://docs.cloud.google.com/sdk/docs/install-sdk), and the
  [plugin](https://docs.cloud.google.com/kubernetes-engine/docs/how-to/cluster-access-for-kubectl)
  that gets kubectl a token. kcx says so when it fetches a cluster and the plugin is
  missing. Where gcloud came from apt or yum, the plugin does too, as the package
  `google-cloud-cli-gke-gcloud-auth-plugin`.
- **Where kcx looks**: in gcloud's current project, or in those you name with `--project`.
- **More than one sign-in**: name the account with `--account ADDRESS`, or in
  `CLOUDSDK_CORE_ACCOUNT`, or by a configuration in `CLOUDSDK_ACTIVE_CONFIG_NAME`, and
  kubectl keeps to it. Without one, kubectl signs in with whichever account is active in
  gcloud by then.

## Oracle OKE

```
brew install oci-cli
oci setup bootstrap         # signs in with your browser, and makes an API key
kcx cloud oci               # list the clusters, mark some, add them
kcx web                     # switch to one of them
```

![kcx cloud oci lists three clusters in two regions; two are marked and added; kcx web fetches one and switches to it; kubectl lists its nodes](../.github/clouds/oci.gif)

*The video shows sample clusters. kcx is tested with a real OKE cluster, from the list to
kubectl, with an API key.*

- **Install**: Oracle's [oci](https://docs.oracle.com/en-us/iaas/Content/API/SDKDocs/cliinstall.htm).
- **An API key**: `oci setup bootstrap` makes one and hands it to Oracle for you;
  `oci setup config` makes one that you upload yourself. One with a passphrase needs that
  in `OCI_CLI_PASSPHRASE` or in oci's config file.
- **A browser session instead of a key**: `oci session authenticate` makes a profile for
  it, and kcx has to be told both: `kcx cloud oci --account NAME --auth security_token`.
  `OCI_CLI_PROFILE` and `OCI_CLI_AUTH` count, too. The session lasts an hour; until it
  ends, `oci session refresh --profile NAME` gives it more, up to a day in all.
- **Where kcx looks**: in every region the account uses, or only in those you name with
  `--region`, and in every compartment it may see.

## Better Stack, or another cloud

kcx has no command for Better Stack, and needs none: any command that writes a kubeconfig
can fetch the clusters of a profile. [betterstack.toml](../examples/profiles/betterstack.toml)
is one for Better Stack's managed Kubernetes. Save it in `~/.config/kcx/profiles/`, put
your clusters in it, and sign in:

```
betterstack signin
kcx run web -- kubectl get namespaces
```

![The profile; kcx run fetches a cluster through it and lists its namespaces; deleting one is refused by the read-only proxy](../.github/clouds/betterstack.gif)

*The video shows a sample cluster. kcx is tested with a real cluster of Better Stack's, one
without servers (nodes).*

- **Install**: Better Stack's [betterstack](https://betterstack.com/docs/cli/).
- **One key for everything**: the kubeconfig holds
  [a cluster-admin token](https://betterstack.com/docs/cloud/kubernetes/kubectl/), and
  kcx keeps it in the cluster's file, which only you can read. So the profile makes its
  clusters read-only by default: `kcx run` and `kcx shell` go through the read-only proxy
  unless you say `--rw`. A plain `kcx web` does not: it switches your terminals to the
  cluster with all its rights.
- **Before an AI tool gets the read-only shell**: run `betterstack signout`, since the
  command hands that token to anything that runs it. kcx needs the sign-in only to fetch a
  cluster. And leave out `--secrets`: on the cluster kcx was tested with, one of the
  Secrets, in `kube-system`, held this same token. kcx 2.3.0 lets them be read without it;
  what newer ones cannot stop is under
  [Read-only](../README.md#read-only-for-ai-tools-and-for-yourself).

For another cloud, start from the same file: its command goes in `command`, and must write
the kubeconfig to `{out}`. [acme.toml](../examples/profiles/acme.toml) shows the rest, a
password from a secret provider included.

## The videos

`bash .github/clouds/record.sh` makes them, with kcx as it is in this repository and the
real kubectl and fzf. [stand-in.sh](../.github/clouds/stand-in.sh) plays the clouds'
command lines, and [cluster.go](../.github/clouds/cluster.go) their clusters. So what kcx
prints is its own, and the clusters, their nodes and the time an answer takes are made up.
