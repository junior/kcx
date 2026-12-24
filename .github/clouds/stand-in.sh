#!/bin/sh
# stand-in.sh - plays the clouds' command lines in the recordings of docs/clouds.md.
# record.sh links it as aws, az, gcloud, oci and betterstack, and as the two programs
# that get kubectl a token, kubelogin and gke-gcloud-auth-plugin. It answers what kcx
# asks of them, in the form of the real ones, and knows nothing else. Every name, id
# and address is made up.
set -eu
tool=${0##*/} place='' name='' group='' id='' out=${KUBECONFIG:-}
all="$tool $*"

# kubeconfig ENTRY USER writes the file kcx asked for. The cluster in it is cluster.go.
kubeconfig() {
  sleep 1
  cat >"$out" <<YAML
apiVersion: v1
kind: Config
current-context: "$1"
clusters: [{name: "$1", cluster: {server: "$(cat "$KCX_DEMO/server")", certificate-authority-data: "$(cat "$KCX_DEMO/ca")"}}]
contexts: [{name: "$1", context: {cluster: "$1", user: "$1"}}]
users: [{name: "$1", user: $2}]
YAML
}
runs() { echo "{exec: {apiVersion: client.authentication.k8s.io/v1beta1, interactiveMode: Never, command: $1, args: [$2]}}"; }
token() { echo "{\"apiVersion\": \"client.authentication.k8s.io/v1beta1\", \"kind\": \"ExecCredential\", \"status\": {\"token\": \"$1\"}}"; }

while [ $# -gt 0 ]; do
  case $1 in
    --name=*) name=${1#*=} ;;
    --region=* | --location=*) place=${1#*=} ;;
    --resource-group=*) group=${1#*=} ;;
    --kubeconfig=* | --file=*) out=${1#*=} ;;
    --file | --output-file) out=$2 ;;
    --cluster-id) id=$2 ;;
    describe | get-credentials | kubeconfig) name=$2 ;;
  esac
  shift
done

sub=/subscriptions/11111111-0000-0000-0000-00000000000
aks=providers/Microsoft.ContainerService/managedClusters
case $all in
  "aws sts get-caller-identity "*) echo '{"Arn": "arn:aws:iam::111122223333:user/jane"}' ;;
  "aws ec2 describe-regions "*) echo '{"Regions": [{"RegionName": "us-east-1"}, {"RegionName": "us-west-2"}]}' ;;
  "aws eks list-clusters --region=us-east-1 "*) sleep 1 && echo '{"clusters": ["batch", "web"]}' ;;
  "aws eks list-clusters "*) echo '{"clusters": ["staging"]}' ;;
  "aws eks describe-cluster "*) echo "{\"cluster\": {\"arn\": \"arn:aws:eks:$place:111122223333:cluster/$name\", \"status\": \"ACTIVE\"}}" ;;
  "aws eks update-kubeconfig "*) kubeconfig "arn:aws:eks:$place:111122223333:cluster/$name" "$(runs aws 'eks, get-token')" ;;
  "aws eks get-token") token aws ;;

  "az account list "*) echo '[{"id": "11111111-0000-0000-0000-000000000001", "name": "Production", "tenantId": "t"},
    {"id": "11111111-0000-0000-0000-000000000002", "name": "Development", "tenantId": "t"}]' ;;
  "az resource list "*0001\ *) sleep 1 && echo "[{\"id\": \"${sub}1/resourceGroups/shop/$aks/web\", \"name\": \"web\", \"location\": \"eastus\", \"provisioningState\": \"Succeeded\"},
    {\"id\": \"${sub}1/resourceGroups/shop/$aks/batch\", \"name\": \"batch\", \"location\": \"eastus\", \"provisioningState\": \"Succeeded\"}]" ;;
  "az resource list "*) echo "[{\"id\": \"${sub}2/resourceGroups/shop-dev/$aks/staging\", \"name\": \"staging\", \"location\": \"westeurope\", \"provisioningState\": \"Succeeded\"}]" ;;
  "az aks show "*) echo '{"provisioningState": "Succeeded", "powerState": {"code": "Running"}}' ;;
  "az aks get-credentials "*) kubeconfig "$name" "$(runs kubelogin 'get-token, --login, azurecli')" ;;
  "kubelogin get-token "*) token azure ;;

  "gcloud config list "*) echo '{"core": {"account": "jane@acme.example", "project": "acme-dev"}}' ;;
  "gcloud container clusters list "*) sleep 1 && echo '[{"name": "batch", "location": "us-central1", "status": "RUNNING"},
    {"name": "web", "location": "us-central1", "status": "RUNNING"}, {"name": "staging", "location": "europe-west1-b", "status": "RUNNING"}]' ;;
  "gcloud container clusters describe "*) echo '{"status": "RUNNING", "endpoint": "203.0.113.10"}' ;;
  "gcloud container clusters get-credentials "*) kubeconfig "gke_acme-prod_${place}_$name" "$(runs gke-gcloud-auth-plugin '')" ;;
  "gke-gcloud-auth-plugin "*) token gcp ;;

  "oci iam region-subscription list "*) echo '{"data": [{"region-name": "us-ashburn-1", "status": "READY"}, {"region-name": "us-phoenix-1", "status": "READY"}]}' ;;
  "oci search "*" us-ashburn-1 "*) sleep 1 && echo '{"data": {"items": [
    {"identifier": "ocid1.cluster.oc1.iad.example-batch", "display-name": "batch", "lifecycle-state": "ACTIVE"},
    {"identifier": "ocid1.cluster.oc1.iad.example-web", "display-name": "web", "lifecycle-state": "ACTIVE"}]}}' ;;
  "oci search "*) echo '{"data": {"items": [{"identifier": "ocid1.cluster.oc1.phx.example-staging", "display-name": "staging", "lifecycle-state": "ACTIVE"}]}}' ;;
  "oci ce cluster get "*) echo "{\"data\": {\"id\": \"$id\", \"name\": \"${id##*-}\", \"lifecycle-state\": \"ACTIVE\", \"endpoints\": {\"public-endpoint\": \"203.0.113.10:6443\"}}}" ;;
  "oci ce cluster create-kubeconfig "*) kubeconfig "context-${id##*-}" "$(runs oci 'ce, cluster, generate-token')" ;;
  "oci ce cluster generate-token") token oci ;;

  "betterstack kubernetes-cluster kubeconfig "*) kubeconfig "$name" "{token: betterstack}" ;;

  *) echo "stand-in.sh has no answer to: $all" >&2 && exit 1 ;;
esac
