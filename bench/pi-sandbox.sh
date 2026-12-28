#!/usr/bin/env bash
# Runs one command (Pi) in a bubblewrap sandbox so it cannot see your home folder:
# no repo, no wiki, no ~/me, no ssh keys, no earlier runs, no scenario files or hidden tests.
#
#   pi-sandbox.sh WORKDIR RUNDIR -- command args...
#
# What the command sees:
#   /                 the system, read-only (go, git, python3, certificates)
#   $HOME             empty, except:
#     .local/share/mise   read-only (Pi and the Go toolchain live here)
#     .pi                 a fake config made for this run: only the bachelor-proxy
#                         provider from your models.json, with a dummy apiKey (the
#                         proxy holds the real one). Never auth.json.
#   /tmp/work         WORKDIR, writable: the project copy. The real path is not shown.
#   /tmp/sessions     RUNDIR/sessions, writable: this run's Pi session only
#   /tmp/gocache      RUNDIR/gocache, writable (go test needs a build cache)
#   /tmp              a fresh tmpfs; the three above are mounted inside it (bwrap can
#                     not create new top-level folders on the read-only root)
# Environment is cleared: only the variables below get through, so keys in your shell
# are not visible to the model. The network is shared so Pi can reach its loopback proxy.
set -euo pipefail

work=${1:?workdir} rundir=${2:?rundir}
[[ ${3:-} == -- ]] || { echo "usage: pi-sandbox.sh WORKDIR RUNDIR -- command..." >&2; exit 2; }
shift 3

command -v bwrap >/dev/null || { echo "pi-sandbox: bwrap not installed (pacman -S bubblewrap)" >&2; exit 2; }
work=$(realpath "$work") rundir=$(realpath "$rundir")
mise=$HOME/.local/share/mise
[[ -d $mise ]] || { echo "pi-sandbox: $mise not found" >&2; exit 2; }

# fake Pi config for this run: only the proxy provider, with a dummy key
mkdir -p "$rundir/pihome/.pi/agent" "$rundir/sessions" "$rundir/gocache"
python3 - "$HOME/.pi/agent/models.json" "$rundir/pihome/.pi/agent/models.json" "${BENCH_PROXY_BASE_URL:-}" <<'PY'
import json, sys
src, dst, base_url = sys.argv[1:]
d = json.load(open(src))
prov = d.get("providers", d)
keep = {k: v for k, v in prov.items() if k == "bachelor-proxy"}
if not keep:
    sys.exit("pi-sandbox: no bachelor-proxy provider in " + src)
# the real key never enters the sandbox: the proxy holds it (openrouter_api_key in .env)
for v in keep.values():
    v["apiKey"] = "sandbox-dummy-key"
    if base_url:
        v["baseUrl"] = base_url
json.dump({"providers": keep} if "providers" in d else keep, open(dst, "w"))
PY

# hide places that can hold sockets or other drives, but only if they exist
# (bwrap can't create a mount point on the read-only root)
mask=()
for d in /run/user /mnt /media; do [[ -d $d ]] && mask+=(--tmpfs "$d"); done

exec bwrap \
  --ro-bind / / --dev /dev --proc /proc --tmpfs /tmp \
  "${mask[@]}" \
  --tmpfs "$HOME" \
  --ro-bind "$mise" "$mise" \
  --bind "$rundir/pihome/.pi" "$HOME/.pi" \
  --bind "$work" /tmp/work \
  --bind "$rundir/sessions" /tmp/sessions \
  --bind "$rundir/gocache" /tmp/gocache \
  --chdir /tmp/work \
  --unshare-pid --unshare-ipc --new-session --die-with-parent \
  --clearenv \
  --setenv HOME "$HOME" --setenv PATH "$PATH" --setenv LANG "${LANG:-C.UTF-8}" \
  --setenv TERM dumb --setenv TMPDIR /tmp \
  --setenv GOCACHE /tmp/gocache --setenv GOPATH /tmp/gocache/gopath \
  --setenv GOTOOLCHAIN local --setenv GOPROXY off \
  -- "$@"
