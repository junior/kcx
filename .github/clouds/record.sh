#!/usr/bin/env bash
# record.sh [CLOUD...] - makes the recordings of docs/clouds.md: all, or those named
# (bash .github/clouds/record.sh aws). It needs go, vhs 2, ffmpeg, gifsicle, zsh, fzf
# and kubectl, and no cloud: stand-in.sh plays the clouds' command lines and cluster.go
# their clusters, behind kcx as this checkout has it.
#
# Each recording has an empty home of its own, and a PATH with nothing on it but the
# stand-ins, kubectl, fzf and the system's own programs: no tool can reach a sign-in
# of yours. kcx prints the paths of what it writes, so the homes are in a place that
# says nothing of you: /tmp/demo, or what DEMO_HOME names. That is a link to a
# temporary directory, and both are gone at the end.
set -euo pipefail
cd "$(dirname "$0")/../.."
here=$PWD/.github/clouds demo=${DEMO_HOME:-/tmp/demo}
[ $# -gt 0 ] || set -- aws azure gcp oci betterstack
[ ! -e "$demo" ] && [ ! -L "$demo" ] || { echo "$demo is there already: move it away first" >&2; exit 1; }
vhs=$(command -v vhs)
run=$(mktemp -d "${TMPDIR:-/tmp}/kcx-videos.XXXXXX")
trap 'kill $(jobs -p) 2>/dev/null || true; rm -rf "$demo" "$run"' EXIT

mkdir "$run/bin" "$run/homes"
ln -s "$run/homes" "$demo"
go build -trimpath -o "$run/bin/kcx" ./cmd/kcx
go build -o "$run/cluster" "$here/cluster.go"
for tool in aws az gcloud oci betterstack kubelogin gke-gcloud-auth-plugin; do
  ln -s "$here/stand-in.sh" "$run/bin/$tool"
done
for tool in kubectl fzf ffmpeg; do
  ln -s "$(command -v "$tool")" "$run/bin/$tool"
done
"$run/cluster" "$run" &
until [ -s "$run/server" ]; do sleep 0.1; done

record() {
  local cloud=$1 home=$demo/$1 color=cyan
  case $cloud in aws) color=yellow ;; azure) color=blue ;; gcp) color=green ;; esac
  mkdir -p "$home/.config/kcx/profiles"
  if [ "$cloud" = betterstack ]; then cp examples/profiles/betterstack.toml "$home/.config/kcx/profiles/"; fi
  cat >"$home/.zshrc" <<ZSHRC
setopt interactivecomments promptsubst transientrprompt
eval "\$(kcx init zsh)"
PROMPT=\$'\n%F{magenta}\u276f%f '
RPROMPT='%F{$color}\$(kcx -c 2>/dev/null)%f'
ZSHRC
  env -i HOME="$home" PATH="$run/bin:/usr/bin:/bin" TMPDIR="$run" KCX_DEMO="$run" TERM=xterm-256color LC_ALL=en_US.UTF-8 \
    "$vhs" --quiet --output "$run/$cloud.gif" "$here/$cloud.tape"
  gifsicle -O3 --colors 64 "$run/$cloud.gif" -o "$here/$cloud.gif"
  echo "$cloud.gif: $(($(wc -c <"$here/$cloud.gif") / 1000)) kB"
}

recordings=()
for cloud; do
  record "$cloud" &
  recordings+=($!)
done
for recording in "${recordings[@]}"; do wait "$recording"; done
