#!/usr/bin/env bash
set -euo pipefail

latest_tag() {
  local repo="$1" line tag sha
  line=$(gh api --paginate "repos/${repo}/tags?per_page=100" \
    --jq '.[] | select(.name | test("^v(0|[1-9][0-9]*)\\.(0|[1-9][0-9]*)\\.(0|[1-9][0-9]*)$")) | [.name, .commit.sha] | @tsv' \
    | LC_ALL=C sort -V | tail -n 1)
  IFS=$'\t' read -r tag sha <<< "$line"
  if [[ ! "$tag" =~ ^v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$ || ! "$sha" =~ ^[0-9a-f]{40}$ ]]; then
    echo "No valid stable version tag found for ${repo}" >&2
    return 1
  fi
  printf '%s\t%s\n' "${tag#v}" "$sha"
}

IFS=$'\t' read -r ecs_version ecs_sha < <(latest_tag elastic/ecs)
IFS=$'\t' read -r apm_version apm_sha < <(latest_tag elastic/apm-data)
if [[ -z "$ecs_version" || -z "$ecs_sha" || -z "$apm_version" || -z "$apm_sha" ]]; then
  echo "Failed to discover both upstream versions" >&2
  exit 1
fi
{
  echo "ecs_version=$ecs_version"
  echo "ecs_sha=$ecs_sha"
  echo "apm_version=$apm_version"
  echo "apm_sha=$apm_sha"
  echo "tag=${ecs_version}+apm${apm_version}"
} >> "$GITHUB_OUTPUT"
