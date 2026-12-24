#!/bin/sh
set -eu

REPO="smarticen/rex-ade"
PREFIX="${REX_ADE_PREFIX:-$HOME/.local/bin}"
VERSION="latest"
FROM_SOURCE=0
NO_PATH=0
NO_REX_CONFIG=0
DRY_RUN=0
UNINSTALL=0
TMP_DIR=""
MARKER="# added by rex-ade"

cleanup() {
  if [ -n "${TMP_DIR:-}" ] && [ -d "$TMP_DIR" ]; then
    rm -rf "$TMP_DIR"
  fi
}
trap cleanup EXIT HUP INT TERM

usage() {
  cat <<'EOF'
rex-ade installer

Usage:
  install.sh [options]

Options:
  --prefix DIR       Install binary to DIR (default: ~/.local/bin)
  --version TAG      Install a specific release tag (default: latest)
  --repo OWNER/REPO  GitHub repository (default: smarticen/rex-ade)
  --from-source      Build from source instead of downloading a release binary
  --no-path          Do not modify shell profile PATH settings
  --no-rex-config    Do not modify ~/.config/rex/init.lua or reload Rex
  --dry-run          Print what would be done without making changes
  --uninstall        Remove rex-ade binary, Rex plugin, and installer PATH entry
  -h, --help         Show this help
EOF
}

say() {
  printf '%s\n' "$*"
}

die() {
  printf 'rex-ade install error: %s\n' "$*" >&2
  exit 1
}

need_arg() {
  if [ "$#" -lt 2 ] || [ -z "$2" ]; then
    die "missing value for $1"
  fi
}

while [ "$#" -gt 0 ]; do
  case "$1" in
    --prefix)
      need_arg "$@"
      PREFIX="$2"
      shift 2
      ;;
    --version)
      need_arg "$@"
      VERSION="$2"
      shift 2
      ;;
    --repo)
      need_arg "$@"
      REPO="$2"
      shift 2
      ;;
    --from-source)
      FROM_SOURCE=1
      shift
      ;;
    --no-path)
      NO_PATH=1
      shift
      ;;
    --no-rex-config)
      NO_REX_CONFIG=1
      shift
      ;;
    --dry-run)
      DRY_RUN=1
      shift
      ;;
    --uninstall)
      UNINSTALL=1
      shift
      ;;
    -h|--help)
      usage
      exit 0
      ;;
    *)
      die "unknown option: $1 (use --help for usage)"
      ;;
  esac
done

remove_marker_line() {
  rc_file="$1"
  if [ ! -f "$rc_file" ]; then
    return 0
  fi
  if ! grep -Fq "$MARKER" "$rc_file"; then
    return 0
  fi
  if [ "$DRY_RUN" -eq 1 ]; then
    say "[dry-run] Would remove rex-ade PATH entry from $rc_file"
    return 0
  fi
  tmp_rc="${rc_file}.rex-ade.tmp"
  grep -Fv "$MARKER" "$rc_file" > "$tmp_rc" || true
  mv "$tmp_rc" "$rc_file"
  say "Removed PATH entry from $rc_file"
}

if [ "$UNINSTALL" -eq 1 ]; then
  XDG_CFG="${XDG_CONFIG_HOME:-$HOME/.config}"
  XDG_ST="${XDG_STATE_HOME:-$HOME/.local/state}"
  BIN_PATH="$PREFIX/rex-ade"
  PLUGIN_DIR="$XDG_CFG/rex/plugins/rex-ade"

  if [ -e "$BIN_PATH" ]; then
    if [ "$DRY_RUN" -eq 1 ]; then
      say "[dry-run] Would remove $BIN_PATH"
    else
      rm -f "$BIN_PATH"
      say "Removed $BIN_PATH"
    fi
  fi
  if [ -d "$PLUGIN_DIR" ]; then
    if [ "$DRY_RUN" -eq 1 ]; then
      say "[dry-run] Would remove $PLUGIN_DIR"
    else
      rm -rf "$PLUGIN_DIR"
      say "Removed $PLUGIN_DIR"
    fi
  fi
  for rc in "$HOME/.zshrc" "$HOME/.bashrc" "$HOME/.bash_profile" "$HOME/.profile" "$XDG_CFG/fish/config.fish"; do
    remove_marker_line "$rc"
  done
  say "Uninstall complete."
  say "User config/team files preserved in: $XDG_CFG/rex-ade"
  say "Local state/messages preserved in: $XDG_ST/rex-ade"
  say "If you no longer use the plugin, remove 'require(\"plugins.rex-ade\").setup({})' from $XDG_CFG/rex/init.lua."
  exit 0
fi

detect_os() {
  raw_os="$(uname -s)"
  case "$raw_os" in
    Darwin) printf '%s' "darwin" ;;
    Linux) printf '%s' "linux" ;;
    *) die "unsupported operating system: $raw_os (use 'go install github.com/$REPO/cmd/rex-ade@latest' or download a release binary)" ;;
  esac
}

detect_arch() {
  raw_arch="$(uname -m)"
  case "$raw_arch" in
    x86_64|amd64) printf '%s' "amd64" ;;
    arm64|aarch64) printf '%s' "arm64" ;;
    *) die "unsupported architecture: $raw_arch" ;;
  esac
}

download_file() {
  url="$1"
  dest="$2"
  if command -v curl >/dev/null 2>&1; then
    curl -fsSL "$url" -o "$dest"
  elif command -v wget >/dev/null 2>&1; then
    wget -qO "$dest" "$url"
  else
    return 1
  fi
}

sha256_file() {
  file="$1"
  if command -v sha256sum >/dev/null 2>&1; then
    sha256sum "$file" | awk '{print $1}'
  elif command -v shasum >/dev/null 2>&1; then
    shasum -a 256 "$file" | awk '{print $1}'
  else
    return 1
  fi
}

verify_checksum() {
  archive="$1"
  checksums="$2"
  asset_name="$3"
  expected="$(awk -v name="$asset_name" '$2 == name || $2 == "*" name {print $1; exit}' "$checksums")"
  if [ -z "$expected" ]; then
    say "Warning: $asset_name not listed in checksums.txt; skipping checksum verification."
    return 0
  fi
  actual="$(sha256_file "$archive" 2>/dev/null || true)"
  if [ -z "$actual" ]; then
    say "Warning: sha256sum/shasum not found; skipping checksum verification."
    return 0
  fi
  if [ "$actual" != "$expected" ]; then
    die "checksum mismatch for $asset_name (expected $expected, got $actual)"
  fi
  say "Verified SHA-256 checksum for $asset_name"
}

detect_shell_rc() {
  sh_name="$(basename -- "${SHELL:-sh}")"
  case "$sh_name" in
    zsh)
      printf '%s' "$HOME/.zshrc"
      ;;
    bash)
      if [ -f "$HOME/.bashrc" ] || [ ! -f "$HOME/.bash_profile" ]; then
        printf '%s' "$HOME/.bashrc"
      else
        printf '%s' "$HOME/.bash_profile"
      fi
      ;;
    fish)
      printf '%s' "${XDG_CONFIG_HOME:-$HOME/.config}/fish/config.fish"
      ;;
    *)
      printf '%s' "$HOME/.profile"
      ;;
  esac
}

ensure_path_entry() {
  if [ "$NO_PATH" -eq 1 ]; then
    return 0
  fi
  case ":$PATH:" in
    *":$PREFIX:"*)
      return 0
      ;;
  esac
  rc_file="$(detect_shell_rc)"
  sh_name="$(basename -- "${SHELL:-sh}")"
  if [ "$sh_name" = "fish" ]; then
    line="fish_add_path \"$PREFIX\" $MARKER"
  else
    line="export PATH=\"$PREFIX:\$PATH\" $MARKER"
  fi
  if [ -f "$rc_file" ] && grep -Fq "$MARKER" "$rc_file" && grep -Fq "$PREFIX" "$rc_file"; then
    return 0
  fi
  if [ "$DRY_RUN" -eq 1 ]; then
    say "[dry-run] Would append to $rc_file: $line"
    return 0
  fi
  mkdir -p "$(dirname -- "$rc_file")"
  {
    printf '\n%s\n' "$line"
  } >> "$rc_file"
  say "Added $PREFIX to PATH in $rc_file"
  say "Open a new shell or run: export PATH=\"$PREFIX:\$PATH\""
}

SCRIPT_DIR=""
if [ -f "$0" ]; then
  SCRIPT_DIR="$(CDPATH= cd -- "$(dirname -- "$0")" 2>/dev/null && pwd || true)"
fi

LOCAL_CHECKOUT=0
if [ -n "$SCRIPT_DIR" ] && [ -f "$SCRIPT_DIR/go.mod" ] && grep -q "module github.com/smarticen/rex-ade" "$SCRIPT_DIR/go.mod" 2>/dev/null; then
  LOCAL_CHECKOUT=1
fi

OS="$(detect_os)"
ARCH="$(detect_arch)"
ASSET="rex-ade_${OS}_${ARCH}.tar.gz"

if [ "$VERSION" = "latest" ]; then
  RELEASE_URL="https://github.com/$REPO/releases/latest/download/$ASSET"
  CHECKSUMS_URL="https://github.com/$REPO/releases/latest/download/checksums.txt"
  SOURCE_TAR_URL="https://github.com/$REPO/archive/refs/heads/main.tar.gz"
else
  RELEASE_URL="https://github.com/$REPO/releases/download/$VERSION/$ASSET"
  CHECKSUMS_URL="https://github.com/$REPO/releases/download/$VERSION/checksums.txt"
  SOURCE_TAR_URL="https://github.com/$REPO/archive/refs/tags/$VERSION.tar.gz"
fi

if [ "$DRY_RUN" -eq 1 ]; then
  say "[dry-run] Target platform : ${OS}/${ARCH}"
  say "[dry-run] Install prefix  : $PREFIX"
  if [ "$LOCAL_CHECKOUT" -eq 1 ] && [ "$VERSION" = "latest" ] && command -v go >/dev/null 2>&1; then
    say "[dry-run] Strategy        : build from local checkout ($SCRIPT_DIR)"
  elif [ "$FROM_SOURCE" -eq 1 ]; then
    say "[dry-run] Strategy        : build from source ($SOURCE_TAR_URL)"
  else
    say "[dry-run] Strategy        : download release ($RELEASE_URL), fallback to source if unavailable"
  fi
  say "[dry-run] Post-install    : $PREFIX/rex-ade setup$( [ "$NO_REX_CONFIG" -eq 1 ] && printf ' --no-rex-config' || true )"
  ensure_path_entry
  exit 0
fi

TMP_DIR="$(mktemp -d)"
BUILT_BIN=""

if [ "$LOCAL_CHECKOUT" -eq 1 ] && [ "$VERSION" = "latest" ] && command -v go >/dev/null 2>&1; then
  say "Building rex-ade from local checkout ($SCRIPT_DIR)..."
  BUILT_BIN="$TMP_DIR/rex-ade"
  (cd "$SCRIPT_DIR" && go build -o "$BUILT_BIN" ./cmd/rex-ade)
else
  if [ "$FROM_SOURCE" -eq 0 ]; then
    say "Downloading $ASSET..."
    ARCHIVE="$TMP_DIR/$ASSET"
    if download_file "$RELEASE_URL" "$ARCHIVE"; then
      CHECKSUMS="$TMP_DIR/checksums.txt"
      if download_file "$CHECKSUMS_URL" "$CHECKSUMS"; then
        verify_checksum "$ARCHIVE" "$CHECKSUMS" "$ASSET"
      fi
      tar -xzf "$ARCHIVE" -C "$TMP_DIR"
      if [ -f "$TMP_DIR/rex-ade" ]; then
        BUILT_BIN="$TMP_DIR/rex-ade"
      else
        BUILT_BIN="$(find "$TMP_DIR" -maxdepth 3 -type f -name rex-ade | head -n 1 || true)"
      fi
      [ -n "$BUILT_BIN" ] || die "release archive did not contain rex-ade binary"
    else
      say "Prebuilt release unavailable for $VERSION (${OS}/${ARCH}); attempting source build fallback..."
    fi
  fi

  if [ -z "$BUILT_BIN" ]; then
    if ! command -v go >/dev/null 2>&1; then
      die "no prebuilt release was downloaded and 'go' is not installed on PATH. Install Go 1.19+ or specify a published --version tag."
    fi
    SRC_DIR=""
    SRC_TAR="$TMP_DIR/src.tar.gz"
    if download_file "$SOURCE_TAR_URL" "$SRC_TAR"; then
      mkdir -p "$TMP_DIR/src"
      tar -xzf "$SRC_TAR" -C "$TMP_DIR/src" --strip-components=1
      SRC_DIR="$TMP_DIR/src"
    elif command -v git >/dev/null 2>&1; then
      SRC_DIR="$TMP_DIR/repo"
      if [ "$VERSION" = "latest" ]; then
        git clone --depth=1 "https://github.com/$REPO.git" "$SRC_DIR"
      else
        git clone --depth=1 --branch "$VERSION" "https://github.com/$REPO.git" "$SRC_DIR"
      fi
    else
      die "failed to download source from $SOURCE_TAR_URL and git is not available"
    fi
    say "Building rex-ade from source..."
    BUILT_BIN="$TMP_DIR/rex-ade"
    if [ "$VERSION" = "latest" ]; then
      (cd "$SRC_DIR" && go build -o "$BUILT_BIN" ./cmd/rex-ade)
    else
      (cd "$SRC_DIR" && go build -ldflags "-X main.version=$VERSION" -o "$BUILT_BIN" ./cmd/rex-ade)
    fi
  fi
fi

mkdir -p "$PREFIX"
cp "$BUILT_BIN" "$PREFIX/rex-ade.tmp"
chmod 755 "$PREFIX/rex-ade.tmp"
mv "$PREFIX/rex-ade.tmp" "$PREFIX/rex-ade"
say "Installed rex-ade to $PREFIX/rex-ade"

if [ "$NO_REX_CONFIG" -eq 1 ]; then
  "$PREFIX/rex-ade" setup --no-rex-config
else
  "$PREFIX/rex-ade" setup
fi

ensure_path_entry

say ""
"$PREFIX/rex-ade" doctor || true
say ""
say "Ready! Open a Rex tab in your project and run:"
say "  rex-ade start"
