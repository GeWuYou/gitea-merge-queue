#!/usr/bin/env bash
set -euo pipefail

# Opt-in installer and verifier for MergeRail dual-profile git hooks:
#   - light    (.githooks-light): fast index-only whitespace, conflict, CRLF, webui-dist, commit-msg
#   - standard (.githooks-standard): light checks + staged gofmt & frontend ESLint

REQUIRED_HOOKS=("pre-commit" "commit-msg")

usage() {
  cat <<'EOF'
Usage: scripts/install-git-hooks.sh [--install | --check] [--profile light|standard]

Options:
  --install                 Configure core.hooksPath to the selected profile (default: light)
                            and ensure hook scripts are executable
  --check                   Verify core.hooksPath and hook executable bits (exits non-zero on mismatch).
                            Without --profile, accepts either light or standard profile.
  --profile light|standard  Select hook profile (.githooks-light or .githooks-standard)
  -h, --help                Show this help message

Examples:
  scripts/install-git-hooks.sh --install
  scripts/install-git-hooks.sh --install --profile standard
  scripts/install-git-hooks.sh --check
  scripts/install-git-hooks.sh --check --profile standard
EOF
}

profile_dir() {
  case "$1" in
    light) echo ".githooks-light" ;;
    standard) echo ".githooks-standard" ;;
    *)
      echo "ERROR: Unknown hook profile '$1'. Expected 'light' or 'standard'." >&2
      exit 2
      ;;
  esac
}

mode=""
profile=""
while (( $# > 0 )); do
  case "$1" in
    --install|--check)
      if [[ -n "$mode" ]]; then
        echo "ERROR: Specify only one of --install or --check." >&2
        exit 2
      fi
      mode="$1"
      shift
      ;;
    --profile)
      if (( $# < 2 )); then
        echo "ERROR: --profile requires a value (light|standard)." >&2
        exit 2
      fi
      profile="$2"
      shift 2
      ;;
    --profile=*)
      profile="${1#--profile=}"
      shift
      ;;
    -h|--help)
      usage
      exit 0
      ;;
    *)
      echo "ERROR: Unknown argument '$1'." >&2
      usage >&2
      exit 2
      ;;
  esac
done

if [[ -z "$mode" ]]; then
  usage >&2
  exit 2
fi

repo_root="$(git rev-parse --show-toplevel 2>/dev/null || true)"
if [[ -z "$repo_root" ]]; then
  echo "ERROR: Must be run inside a Git repository." >&2
  exit 1
fi

check_hook_dir() {
  local dir="$1"
  local status=0
  for hook in "${REQUIRED_HOOKS[@]}"; do
    local hook_path="${repo_root}/${dir}/${hook}"
    if [[ ! -f "$hook_path" ]]; then
      echo "ERROR: Missing hook file: ${hook_path}" >&2
      status=1
    elif [[ ! -x "$hook_path" ]]; then
      echo "ERROR: Hook file is not executable: ${hook_path}" >&2
      status=1
    fi
  done
  return "$status"
}

case "$mode" in
  --install)
    selected_profile="${profile:-light}"
    hooks_dir="$(profile_dir "$selected_profile")"
    for hook in "${REQUIRED_HOOKS[@]}"; do
      hook_path="${repo_root}/${hooks_dir}/${hook}"
      if [[ ! -f "$hook_path" ]]; then
        echo "ERROR: Missing hook file: ${hook_path}" >&2
        exit 1
      fi
      chmod 0755 "$hook_path"
    done
    # Standard profile delegates to light hooks, so keep light hooks executable too.
    if [[ "$selected_profile" == "standard" ]]; then
      for hook in "${REQUIRED_HOOKS[@]}"; do
        light_hook="${repo_root}/.githooks-light/${hook}"
        if [[ -f "$light_hook" ]]; then
          chmod 0755 "$light_hook"
        fi
      done
    fi
    git -C "$repo_root" config core.hooksPath "$hooks_dir"
    echo "Installed ${selected_profile} git hooks: core.hooksPath=${hooks_dir}"
    ;;
  --check)
    configured="$(git -C "$repo_root" config --get core.hooksPath 2>/dev/null || true)"
    status=0
    if [[ -n "$profile" ]]; then
      expected_dir="$(profile_dir "$profile")"
      if [[ "$configured" != "$expected_dir" ]]; then
        echo "ERROR: core.hooksPath is '${configured:-<unset>}', expected '${expected_dir}'." >&2
        status=1
      fi
      if ! check_hook_dir "$expected_dir"; then
        status=1
      fi
      if [[ "$profile" == "standard" ]] && ! check_hook_dir ".githooks-light"; then
        status=1
      fi
      if [[ "$status" -eq 0 ]]; then
        echo "OK: ${profile} git hooks configured (${expected_dir}) and executable."
      fi
    else
      if [[ "$configured" != ".githooks-light" && "$configured" != ".githooks-standard" ]]; then
        echo "ERROR: core.hooksPath is '${configured:-<unset>}', expected '.githooks-light' or '.githooks-standard'." >&2
        exit 1
      fi
      if ! check_hook_dir "$configured"; then
        status=1
      fi
      if [[ "$configured" == ".githooks-standard" ]] && ! check_hook_dir ".githooks-light"; then
        status=1
      fi
      if [[ "$status" -eq 0 ]]; then
        echo "OK: Git hooks configured (${configured}) and executable."
      fi
    fi
    exit "$status"
    ;;
esac
