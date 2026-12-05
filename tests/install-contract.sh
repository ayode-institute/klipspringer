#!/usr/bin/env bash
# © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
# SPDX-License-Identifier: MIT
#
# Licensed under the MIT License. See LICENSE in the repository root.
# https://ayode.institute

set -euo pipefail
root=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd)
work=$(mktemp -d)
trap 'rm -rf -- "$work"' EXIT
mkdir -p "$work/path" "$work/sassaby" "$work/blesbok"
# Explicit command inventory: neither Python executable is available to install.sh.
for command in bash sh sleep dirname cat uname git go mktemp rm mkdir cp chmod mv; do
    ln -s "$(command -v "$command")" "$work/path/$command"
done
cat > "$work/path/opencode" <<'MOCK'
#!/usr/bin/env bash
printf 'opencode v2.4.2\n'
MOCK
for dependency in sassaby blesbok; do
    cat > "$work/$dependency/install.sh" <<'MOCK'
#!/usr/bin/env bash
set -euo pipefail
printf '%s\n' "$0" >> "$INSTALL_FIXTURE_CALLS"
MOCK
    chmod 755 "$work/$dependency/install.sh"
    cat > "$work/path/$dependency" <<'MOCK'
#!/usr/bin/env bash
exit 0
MOCK
    chmod 755 "$work/path/$dependency"
done
chmod 755 "$work/path/opencode"
export INSTALL_FIXTURE_CALLS="$work/dependency-calls"
export KLIP_SASSABY_SOURCE="$work/sassaby" KLIP_BLESBOK_SOURCE="$work/blesbok"
export KLIP_INSTALL_ROOT="$work/prefix"
export PATH="$work/path"
export CGO_ENABLED=0
unset KLIP_FUSE_TEST KLIP_STORAGE_MEASURE
! command -v python
! command -v python3
bash "$root/install.sh" --dry-run
[[ ! -e "$KLIP_INSTALL_ROOT" && ! -e "$INSTALL_FIXTURE_CALLS" ]]
bash "$root/install.sh" --check
bash "$root/install.sh"
[[ -x "$KLIP_INSTALL_ROOT/bin/klipspringer" ]]
[[ -s "$KLIP_INSTALL_ROOT/share/klipspringer/LICENSE" ]]
[[ -s "$KLIP_INSTALL_ROOT/share/klipspringer/plugin/server.mjs" ]]
[[ -s "$KLIP_INSTALL_ROOT/share/klipspringer/plugin/package.json" ]]
mapfile -t calls < "$INSTALL_FIXTURE_CALLS"
[[ ${#calls[@]} == 2 ]]
[[ ${calls[0]} == "$work/sassaby/install.sh" && ${calls[1]} == "$work/blesbok/install.sh" ]]
"$KLIP_INSTALL_ROOT/bin/klipspringer" --help
# A wrong supported-runtime version refuses before dependency installers run.
cat > "$work/path/opencode" <<'MOCK'
#!/usr/bin/env bash
printf 'opencode v0.0.0\n'
MOCK
if bash "$root/install.sh"; then
    printf 'Wrong OpenCode version was accepted\n' >&2
    exit 1
fi
mapfile -t after_calls < "$INSTALL_FIXTURE_CALLS"
[[ ${#after_calls[@]} == 2 ]]
printf 'PASS disposable install, dependency isolation, exact version and no-Python CLI\n'
