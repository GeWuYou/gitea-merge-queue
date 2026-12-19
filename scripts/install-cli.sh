#!/bin/sh
set -eu

# Native MergeRail CLI installer for Linux, macOS, and WSL2.
# Usage:
#   curl -fsSL https://raw.githubusercontent.com/GeWuYou/mergerail/main/scripts/install-cli.sh | sh
# Environment overrides:
#   MERGERAIL_REPO        GitHub owner/repo (default: GeWuYou/mergerail)
#   MERGERAIL_VERSION     Release tag (e.g. v0.10.0) or "latest" (default: latest)
#   MERGERAIL_INSTALL_DIR Installation directory (default: $HOME/.local/bin)
#   GITHUB_TOKEN / GH_TOKEN Optional token to avoid GitHub API rate limits

REPO="${MERGERAIL_REPO:-GeWuYou/mergerail}"
VERSION="${MERGERAIL_VERSION:-latest}"
INSTALL_DIR="${MERGERAIL_INSTALL_DIR:-$HOME/.local/bin}"
TOKEN="${GITHUB_TOKEN:-${GH_TOKEN:-}}"

need_cmd() {
  if ! command -v "$1" >/dev/null 2>&1; then
    echo "error: required command '$1' not found" >&2
    exit 1
  fi
}

need_cmd curl
need_cmd tar

OS_RAW="$(uname -s)"
case "$OS_RAW" in
  Linux)  GOOS="linux" ;;
  Darwin) GOOS="darwin" ;;
  *)
    echo "error: unsupported OS '$OS_RAW' (supported: Linux, Darwin; on Windows use install-cli.ps1)" >&2
    exit 1
    ;;
esac

ARCH_RAW="$(uname -m)"
case "$ARCH_RAW" in
  x86_64|amd64)  GOARCH="amd64" ;;
  aarch64|arm64) GOARCH="arm64" ;;
  *)
    echo "error: unsupported architecture '$ARCH_RAW' (supported: amd64, arm64)" >&2
    exit 1
    ;;
esac

fetch() {
  url="$1"
  out="$2"
  if [ -n "$TOKEN" ]; then
    curl -fsSL --proto '=https' --tlsv1.2 \
      -H "Authorization: Bearer $TOKEN" \
      -H "User-Agent: mergerail-installer" \
      -o "$out" "$url"
  else
    curl -fsSL --proto '=https' --tlsv1.2 \
      -H "User-Agent: mergerail-installer" \
      -o "$out" "$url"
  fi
}

sha256_file() {
  if command -v sha256sum >/dev/null 2>&1; then
    sha256sum "$1" | awk '{print $1}'
  elif command -v shasum >/dev/null 2>&1; then
    shasum -a 256 "$1" | awk '{print $1}'
  else
    echo "error: neither sha256sum nor shasum found; refusing unverified install" >&2
    exit 1
  fi
}

TMPDIR_WORK="$(mktemp -d)"
trap 'rm -rf "$TMPDIR_WORK"' EXIT INT TERM

if [ "$VERSION" = "latest" ]; then
  API_URL="https://api.github.com/repos/${REPO}/releases/latest"
  META_FILE="$TMPDIR_WORK/release.json"
  fetch "$API_URL" "$META_FILE"
  TAG="$(sed -n 's/.*"tag_name"[[:space:]]*:[[:space:]]*"\([^"]*\)".*/\1/p' "$META_FILE" | head -n 1)"
  if [ -z "$TAG" ]; then
    echo "error: could not determine latest release tag from $API_URL" >&2
    exit 1
  fi
else
  case "$VERSION" in
    v*) TAG="$VERSION" ;;
    *)  TAG="v$VERSION" ;;
  esac
fi

ASSET="mergerail_${TAG}_${GOOS}_${GOARCH}.tar.gz"
BASE_DL="https://github.com/${REPO}/releases/download/${TAG}"
ARCHIVE_FILE="$TMPDIR_WORK/$ASSET"
SUMS_FILE="$TMPDIR_WORK/SHA256SUMS.txt"

echo "Installing mergerail ${TAG} (${GOOS}/${GOARCH}) from ${REPO}..." >&2
fetch "${BASE_DL}/SHA256SUMS.txt" "$SUMS_FILE"
EXPECTED_SHA="$(awk -v name="$ASSET" '{f=$2; sub(/^\*/, "", f); sub(/^\.\//, "", f); if (f == name) {print tolower($1); exit}}' "$SUMS_FILE")"
if [ -z "$EXPECTED_SHA" ]; then
  echo "error: SHA256SUMS.txt for ${TAG} does not list ${ASSET}" >&2
  exit 1
fi

fetch "${BASE_DL}/${ASSET}" "$ARCHIVE_FILE"
ACTUAL_SHA="$(sha256_file "$ARCHIVE_FILE" | tr '[:upper:]' '[:lower:]')"
if [ "$ACTUAL_SHA" != "$EXPECTED_SHA" ]; then
  echo "error: SHA-256 mismatch for ${ASSET} (expected ${EXPECTED_SHA}, got ${ACTUAL_SHA})" >&2
  exit 1
fi

tar -xzf "$ARCHIVE_FILE" -C "$TMPDIR_WORK" mergerail
if [ ! -f "$TMPDIR_WORK/mergerail" ]; then
  echo "error: extracted archive did not contain mergerail binary" >&2
  exit 1
fi

mkdir -p "$INSTALL_DIR"
STAGED="$INSTALL_DIR/.mergerail.install.$$"
cp "$TMPDIR_WORK/mergerail" "$STAGED"
chmod 0755 "$STAGED"
mv -f "$STAGED" "$INSTALL_DIR/mergerail"

echo "Installed: $INSTALL_DIR/mergerail"
"$INSTALL_DIR/mergerail" version

case ":$PATH:" in
  *":$INSTALL_DIR:"*) ;;
  *)
    echo ""
    echo "Note: $INSTALL_DIR is not currently on your PATH. Add it to your shell profile:"
    echo "  export PATH=\"$INSTALL_DIR:\$PATH\""
    ;;
esac

echo ""
echo "Next steps:"
echo "  mergerail auth login --url \"https://your-mergerail-host\""
echo "  mergerail update --check"
