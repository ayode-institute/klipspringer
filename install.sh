#!/usr/bin/env bash
# © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
# SPDX-License-Identifier: MIT
#
# Licensed under the MIT License. See LICENSE in the repository root.
# https://ayode.institute

set -euo pipefail
root=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)
case "${1:-}" in
  --dry-run)
    cat <<'PLAN'
Require Linux, Git, Go and OpenCode 2.4.2.
Install Sassaby and Blesbok from selected source checkouts or refs.
Run Klipspringer Go tests and build the Go CLI with its embedded OpenCode plugin.
Install the native binary, canonical plugin sources and MIT license.
No Python runtime or Python CLI wrapper is installed.
Set KLIP_SASSABY_SOURCE / KLIP_BLESBOK_SOURCE to use reviewed local checkouts.
Set KLIP_SASSABY_REF / KLIP_BLESBOK_REF to select revisions (default main).
Set KLIP_INSTALL_ROOT to choose the destination prefix (default ~/.local).
No mount, daemon, model inference, push or repository publication is performed.
PLAN
    exit 0 ;;
  --check)
    command -v go >/dev/null
    command -v blesbok
    command -v sassaby
    test "$(opencode --version)" = 'opencode v2.4.2'
    test -r /dev/fuse && test -w /dev/fuse
    exit 0 ;;
  '') ;;
  *) echo 'Usage: ./install.sh [--dry-run|--check]' >&2; exit 2 ;;
esac
[[ $(uname -s) == Linux ]]
command -v git >/dev/null
command -v go >/dev/null
test "$(opencode --version)" = 'opencode v2.4.2'
cache=$(mktemp -d)
trap 'rm -rf -- "$cache"' EXIT
sassaby_source=${KLIP_SASSABY_SOURCE:-$cache/sassaby}
blesbok_source=${KLIP_BLESBOK_SOURCE:-$cache/blesbok}
if [[ -z ${KLIP_SASSABY_SOURCE:-} ]]; then
    git clone https://github.com/ayode-institute/sassaby.git "$sassaby_source"
    git -C "$sassaby_source" checkout --detach "${KLIP_SASSABY_REF:-main}"
fi
if [[ -z ${KLIP_BLESBOK_SOURCE:-} ]]; then
    git clone https://github.com/ayode-institute/blesbok.git "$blesbok_source"
    git -C "$blesbok_source" checkout --detach "${KLIP_BLESBOK_REF:-main}"
fi
"$sassaby_source/install.sh"
BLESBOK_SASSABY_SOURCE="$sassaby_source" "$blesbok_source/install.sh"
(cd "$root" && go test -count=1 ./... && go build -trimpath -o "$cache/klipspringer" ./cmd/klipspringer)
prefix=${KLIP_INSTALL_ROOT:-$HOME/.local}
app="$prefix/share/klipspringer"
mkdir -p "$prefix/bin" "$app/plugin"
cp "$root/LICENSE" "$app/LICENSE"
cp "$root/plugin/server.mjs" "$root/plugin/package.json" "$app/plugin/"
# Materialize beside the destination and rename only after the full build succeeds.
installed=$(mktemp "$prefix/bin/.klipspringer.XXXXXXXX")
trap 'rm -f -- "$installed"; rm -rf -- "$cache"' EXIT
cp "$cache/klipspringer" "$installed"
chmod 755 "$installed"
mv -f -- "$installed" "$prefix/bin/klipspringer"
printf 'Installed Go klipspringer in %s/bin. OpenCode 2.4.2 is checked at launch.\n' "$prefix"
