#!/usr/bin/env bash
# Publish staged TECHO5 Home assets as a GitHub release.

set -euo pipefail

DEFAULT_ASSET_DIR='/tmp/techo5-home-release-assets/v0.2.0'

print_help() {
    cat <<EOF
Usage:
    scripts/publish_release.sh [options]

Options:
    -a DIR       release asset directory (default: ${DEFAULT_ASSET_DIR})
    -d TEXT      release notes body
    -F FILE      read release notes body from FILE
    -h           print help
    -n           dry run; print the planned gh command without publishing
    -p           mark the release as a prerelease
    -r REPO      GitHub repository in OWNER/REPO form (required; or GH_REPO)
    -t TAG       release tag (required)
    -T TITLE     release title (default: tag)
    -y           do not prompt for confirmation

The script validates SHA256SUMS before publishing. It never contacts a TECHO5
target and does not run unless explicitly invoked.
EOF
}

die() {
    printf 'ERROR: %s\n' "$*" >&2
    exit 1
}

require_command() {
    command -v "$1" >/dev/null 2>&1 || die "$1 is required"
}

repo_root() {
    git rev-parse --show-toplevel 2>/dev/null || pwd
}

confirm_release() {
    local repo=$1
    local tag=$2
    local title=$3
    local asset_dir=$4
    local count=$5

    cat <<EOF
About to publish GitHub release:
  repository: ${repo}
  tag:        ${tag}
  title:      ${title}
  asset dir:  ${asset_dir}
  assets:     ${count}
EOF
    read -r -p 'Continue? [y/N] ' answer
    [[ "$answer" == 'y' || "$answer" == 'Y' ]]
}

asset_dir=''
body=''
body_file=''
prerelease=0
repo=${GH_REPO:-}
tag=''
title=''
yes=0
dry_run=0

while getopts ':a:d:F:hpnpr:t:T:y' opt; do
    case "$opt" in
        a) asset_dir=$OPTARG ;;
        d) body=$OPTARG ;;
        F) body_file=$OPTARG ;;
        h) print_help; exit 0 ;;
        n) dry_run=1 ;;
        p) prerelease=1 ;;
        r) repo=$OPTARG ;;
        t) tag=$OPTARG ;;
        T) title=$OPTARG ;;
        y) yes=1 ;;
        :) die "option -$OPTARG requires an argument" ;;
        \?) die "unknown option: -$OPTARG" ;;
    esac
done
shift $((OPTIND - 1))
(($# == 0)) || die "unexpected positional arguments: $*"

require_command gh
require_command git
require_command sha256sum
cd "$(repo_root)"

asset_dir=${asset_dir:-$DEFAULT_ASSET_DIR}
[[ -d "$asset_dir" ]] || die "asset directory does not exist: $asset_dir"
[[ -n "$repo" ]] || die 'GitHub repository required: pass -r OWNER/REPO or set GH_REPO'
[[ -n "$tag" ]] || die 'release tag required: pass -t TAG'
[[ -z "$body_file" || -f "$body_file" ]] || die "release notes file does not exist: $body_file"
[[ -f "$asset_dir/SHA256SUMS" ]] || die "SHA256SUMS missing in: $asset_dir"

if ! (cd "$asset_dir" && sha256sum -c SHA256SUMS >/dev/null); then
    die 'release checksum validation failed'
fi

assets=()
while IFS= read -r -d '' file; do
    assets+=("$file")
done < <(find "$asset_dir" -maxdepth 1 -type f -print0 | sort -z)
((${#assets[@]} > 0)) || die "no release assets found in: $asset_dir"
title=${title:-$tag}

if ((dry_run == 1)); then
    printf 'Dry run: no release published.\n'
    printf '  repository: %s\n  tag: %s\n  assets: %d\n' "$repo" "$tag" "${#assets[@]}"
    exit 0
fi

if ((yes == 0)); then
    confirm_release "$repo" "$tag" "$title" "$asset_dir" "${#assets[@]}" || die 'release cancelled'
fi

gh_args=(release create "$tag" "${assets[@]}" --title "$title" --repo "$repo")
if [[ -n "$body_file" ]]; then
    gh_args+=(--notes-file "$body_file")
elif [[ -n "$body" ]]; then
    gh_args+=(--notes "$body")
else
    gh_args+=(--generate-notes)
fi
if ((prerelease == 1)); then
    gh_args+=(--prerelease)
fi

gh "${gh_args[@]}"
