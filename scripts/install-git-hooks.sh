#!/usr/bin/env bash
set -euo pipefail

# Opt-in installer and verifier for MergeRail lightweight git hooks (.githooks-light).

HOOKS_DIR=".githooks-light"
REQUIRED_HOOKS=("pre-commit" "commit-msg")

usage() {
  cat <<'EOF'
Usage: scripts/install-git-hooks.sh [--install | --check]

Options:
  --install   Configure core.hooksPath to .githooks-light and ensure hooks are executable
  --check     Verify core.hooksPath and hook executable bits (exits non-zero on mismatch)
  -h, --help  Show this help message
EOF
}

repo_root="$(git rev-parse --show-toplevel 2>/dev/null || true)"
if [[ -z "$repo_root" ]]; then
  echo "ERROR: Must be run inside a Git repository." >&2
  exit 1
fi

mode="${1:-}"
case "$mode" in
  --install)
    for hook in "${REQUIRED_HOOKS[@]}"; do
      hook_path="${repo_root}/${HOOKS_DIR}/${hook}"
      if [[ ! -f "$hook_path" ]]; then
        echo "ERROR: Missing hook file: ${hook_path}" >&2
        exit 1
      fi
      chmod 0755 "$hook_path"
    done
    git -C "$repo_root" config core.hooksPath "$HOOKS_DIR"
    echo "Installed lightweight git hooks: core.hooksPath=${HOOKS_DIR}"
    ;;
  --check)
    status=0
    configured="$(git -C "$repo_root" config --get core.hooksPath 2>/dev/null || true)"
    if [[ "$configured" != "$HOOKS_DIR" ]]; then
      echo "ERROR: core.hooksPath is '${configured:-<unset>}', expected '${HOOKS_DIR}'." >&2
      status=1
    fi
    for hook in "${REQUIRED_HOOKS[@]}"; do
      hook_path="${repo_root}/${HOOKS_DIR}/${hook}"
      if [[ ! -f "$hook_path" ]]; then
        echo "ERROR: Missing hook file: ${hook_path}" >&2
        status=1
      elif [[ ! -x "$hook_path" ]]; then
        echo "ERROR: Hook file is not executable: ${hook_path}" >&2
        status=1
      fi
    done
    if [[ "$status" -eq 0 ]]; then
      echo "OK: Lightweight git hooks configured (${HOOKS_DIR}) and executable."
    fi
    exit "$status"
    ;;
  -h|--help)
    usage
    ;;
  *)
    usage >&2
    exit 2
    ;;
esac
