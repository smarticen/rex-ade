#!/usr/bin/env bash
# Exercise the local installer with disposable paths and no live Rex service.
set -euo pipefail
cd "$(dirname "$0")/.."
command -v go >/dev/null
command -v jq >/dev/null
lab="$(mktemp -d /tmp/rex-ade-install.XXXXXXXX)"
trap 'rm -rf -- "$lab"' EXIT
trap 'exit 130' INT TERM
# Keep the module cache reachable after isolating HOME.
GOMODCACHE="$(go env GOMODCACHE)"
GOCACHE="$(go env GOCACHE)"
export GOMODCACHE GOCACHE
export HOME="$lab/home" SHELL=/bin/bash
export XDG_CONFIG_HOME="$HOME/my configs" XDG_STATE_HOME="$HOME/my state"
export XDG_CACHE_HOME="$HOME/.cache" XDG_DATA_HOME="$HOME/.local/share"
export REX_BIN="$lab/rex" ADE_INSTALL_LOG="$lab/commands"
unset REX_ADE_CONFIG_DIR REX_ADE_STATE_DIR REX_ADE_PREFIX REX_BLOCK REX_CLIENT REX_SESSION REX_WINDOW CODEX_THREAD_ID CODEX_SESSION_ID
mkdir -p "$HOME" "$XDG_CONFIG_HOME/rex"
cat > "$REX_BIN" <<'EOF'
#!/bin/sh
printf '%s\n' "$*" >> "$ADE_INSTALL_LOG"
[ "$*" = 'config reload' ]
EOF
chmod 700 "$REX_BIN"
prefix="$HOME/agent bin/\$local"
bin="$prefix/rex-ade"
cfg="$XDG_CONFIG_HOME/rex-ade"
init="$XDG_CONFIG_HOME/rex/init.lua"
plugin="$XDG_CONFIG_HOME/rex/plugins/rex-ade"
profile="$HOME/.bashrc"
printf '%s\n' '# added by rex-ade user note' > "$lab/profile"
printf '%s\n' 'local custom = true' 'return custom' > "$lab/init"
ln -s "$lab/init" "$init"
ln -s "$lab/profile" "$profile"
chmod 600 "$lab/profile" "$lab/init"

install_local() { ./install.sh --from-source --prefix "$prefix" "$@" > "$lab/installer.log"; }
install_local --dry-run
[[ ! -e "$bin" && ! -e "$cfg" && ! -e "$ADE_INSTALL_LOG" ]]
install_local --no-path --no-rex-config
[[ -x "$bin" && ! -e "$ADE_INSTALL_LOG" && ! -f "$cfg/status_hook.lua" ]]
grep -q "plugins.rex-ade" "$init" && exit 1
grep -q 'export PATH' "$profile" && exit 1
cmp "$cfg/SKILL.md" skill/SKILL.md
cmp "$plugin/lua/switcher.lua" lua/switcher.lua
cmp "$plugin/lua/actions.lua" lua/actions.lua
cmp "$plugin/init.lua" init.lua
[[ ! -e "$plugin/lua/status_hook.lua" ]]
"$bin" doctor --write-harnesses --json 2>"$lab/doctor" | jq -e 'length >= 6' >/dev/null
printf '\n# local settings\n' >> "$cfg/harnesses.toml"
cp "$cfg/harnesses.toml" "$lab/expected"
"$bin" doctor --write-harnesses --json | jq -e 'length >= 6' >/dev/null
cmp "$lab/expected" "$cfg/harnesses.toml"

# Repair commands still work if an interrupted edit left invalid syntax.
printf '%s\n' '[broken' > "$cfg/harnesses.toml"
"$bin" status --json | jq -e 'length==0' >/dev/null
"$bin" inbox > "$lab/inbox"
"$bin" team path >/dev/null
if "$bin" doctor --json >"$lab/out" 2>"$lab/error"; then exit 1; fi
grep -q 'harnesses.toml' "$lab/error"
cp "$lab/expected" "$cfg/harnesses.toml"

# Validate the shipped team examples without starting a real harness.
mkdir -p "$lab/tools"
ln -s "$REX_BIN" "$lab/tools/codex"
tool_path="$lab/tools:$PATH"
team="$lab/team with spaces.md"
for doc in docs/usage.md skill/SKILL.md; do
  awk '/^```yaml$/ { show=1; next } /^```$/ && show { exit } show' "$doc" > "$lab/team.md"
  PATH="$tool_path" "$bin" team validate --file "$lab/team.md" > "$lab/validation"
  if [[ "$doc" == docs/usage.md ]]; then cp "$lab/team.md" "$team"; fi
done

# Exercise the installed commands against a hand-edited team, including
# an invalid edit and undoing a removal that also changed the workflow.
(
  export PATH="$tool_path"
  printf '\n# Agreement\nKeep the design notes.\n' >> "$team"
  cp "$team" "$lab/original"
  "$bin" team validate --file "$team" >/dev/null
  cmp "$lab/original" "$team"
  "$bin" team member set @coder --file "$team" --role '开发 #2' --readonly >/dev/null
  "$bin" team member set @coder --file "$team" --readonly=false >/dev/null
  "$bin" team validate --file "$team" | grep -F '开发 #2' >/dev/null
  cp "$team" "$lab/edited"
  if "$bin" team member set @coder --file "$team" --repo ../other >/dev/null 2>&1; then exit 1; fi
  cmp "$lab/edited" "$team"
  "$bin" team member rm @coder --file "$team" >/dev/null
  "$bin" team validate --file "$team" >/dev/null
  if grep -Fq coder "$team"; then exit 1; fi
  grep -Fqx 'Keep the design notes.' "$team"
  "$bin" team history --file "$team" | grep -F '1. ' >/dev/null
  "$bin" team undo --file "$team" >/dev/null
  cmp "$lab/edited" "$team"
)

install_local
install_local
[[ "$(grep -cx 'config reload' "$ADE_INSTALL_LOG")" == 2 ]]
[[ "$(grep -c 'plugins.rex-ade' "$init")" == 1 && "$(tail -1 "$init")" == 'return custom' ]]
[[ -L "$init" && -L "$profile" && "$(grep -c 'export PATH' "$profile")" == 1 ]]
# shellcheck source=/dev/null
( source "$profile"; [[ "$(command -v rex-ade)" == "$bin" ]] )
printf 'keep\n' > "$plugin/lua/user.txt"
mkdir -p "$XDG_STATE_HOME/rex-ade"
printf 'keep\n' > "$XDG_STATE_HOME/rex-ade/notes"
install_local --uninstall --dry-run
[[ -x "$bin" && -f "$plugin/init.lua" ]]
install_local --uninstall
[[ ! -e "$bin" && ! -e "$plugin/init.lua" && ! -e "$plugin/lua/actions.lua" && ! -e "$plugin/lua/switcher.lua" ]]
[[ -L "$init" && -L "$profile" && -f "$plugin/lua/user.txt" && -f "$XDG_STATE_HOME/rex-ade/notes" ]]
grep -Fqx '# added by rex-ade user note' "$profile"
grep -q 'export PATH' "$profile" && exit 1
grep -q 'plugins.rex-ade' "$init" && exit 1
grep -Fqx 'return custom' "$init"
cmp "$lab/expected" "$cfg/harnesses.toml"
echo 'Isolated install, JSON output, upgrade and uninstall passed'

# Exercise the release path without downloading or running a published build.
asset="rex-ade_$(go env GOOS)_$(go env GOARCH).tar.gz"
export ADE_TEST_RELEASE="$lab/release"
mkdir -p "$ADE_TEST_RELEASE"
go build -trimpath -ldflags '-X main.version=v0.0.0-test' -o "$lab/rex-ade" ./cmd/rex-ade
tar -C "$lab" -czf "$ADE_TEST_RELEASE/$asset" rex-ade
(
  cd "$ADE_TEST_RELEASE"
  if command -v sha256sum >/dev/null; then
    sha256sum "$asset" > checksums.txt
  else
    shasum -a 256 "$asset" > checksums.txt
  fi
)
cat > "$lab/tools/curl" <<'EOF'
#!/bin/sh
set -eu
[ "$3" = "-o" ]
case "$2" in
  */releases/download/v0.0.0-test/*) cp "$ADE_TEST_RELEASE/${2##*/}" "$4" ;;
  *) exit 1 ;;
esac
EOF
# Even a broken URL or an unexpected platform must stay offline.
printf '#!/bin/sh\nexit 1\n' > "$lab/tools/git"
chmod 700 "$lab/tools/curl" "$lab/tools/git"
install_release() {
  PATH="$tool_path" ./install.sh --version v0.0.0-test --prefix "$prefix" --no-path --no-rex-config >"$lab/installer.log" 2>&1
}
install_release || { cat "$lab/installer.log" >&2; exit 1; }
grep -Fq "Verified SHA-256 checksum for $asset" "$lab/installer.log"
[[ "$("$bin" version)" == v0.0.0-test ]]
cmp "$lab/rex-ade" "$bin"
cmp "$plugin/lua/switcher.lua" lua/switcher.lua
[[ ! -e "$plugin/lua/status_hook.lua" ]]
printf 'corrupt' >> "$ADE_TEST_RELEASE/$asset"
if install_release; then echo 'Accepted a damaged release' >&2; exit 1; fi
grep -Fq "checksum mismatch" "$lab/installer.log"
cmp "$lab/rex-ade" "$bin"
echo 'Offline release install and checksum rejection passed'
