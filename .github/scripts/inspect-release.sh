#!/usr/bin/env bash
set -euo pipefail

release=$(gh api --paginate "repos/${GITHUB_REPOSITORY}/releases?per_page=100" \
  --jq '.[] | select(.tag_name == env.TARGET_TAG)')
if [[ -z "$release" ]]; then
  refs=$(gh api "repos/${GITHUB_REPOSITORY}/git/matching-refs/tags/${TARGET_TAG}" \
    --jq '.[] | select(.ref == ("refs/tags/" + env.TARGET_TAG)) | .ref')
  if [[ -n "$refs" ]]; then
    echo "Tag ${TARGET_TAG} exists without a release; refusing to reuse it." >&2
    exit 1
  fi
  echo "state=new" >> "$GITHUB_OUTPUT"
  echo "ref=$GITHUB_SHA" >> "$GITHUB_OUTPUT"
  exit 0
fi

if ! jq -e --arg ecs "ECS commit: ${ECS_SHA}" --arg apm "APM commit: ${APM_SHA}" --arg otel "OTel commit: ${OTEL_SHA}" \
  '(.body // "" | split("\n")) as $lines | ($lines | index($ecs)) != null and ($lines | index($apm)) != null and ($lines | index($otel)) != null' <<< "$release" > /dev/null; then
  echo "Release ${TARGET_TAG} does not match the selected source commits." >&2
  exit 1
fi

if [[ $(jq -r '.draft' <<< "$release") == false ]]; then
  if ! jq -e '[.assets[].name] as $a | (["ecs","apm","combined","otel-export"] | map(. as $n | [$n+".yaml",$n+"-definition-manifest.yaml",$n+"-manifest.yaml",$n+"-resolved.yaml",$n+"-docs.html"]) | add) + ["otel-manifest.yaml","otel-resolved.yaml"] | all(.[]; . as $n | $a | index($n) != null)' <<< "$release" > /dev/null; then
    echo "Published release ${TARGET_TAG} is missing required assets; refusing to modify it." >&2
    exit 1
  fi
  echo "state=published" >> "$GITHUB_OUTPUT"
  exit 0
fi

ref=$(gh api "repos/${GITHUB_REPOSITORY}/git/ref/tags/${TARGET_TAG}" \
  --jq 'if .object.type == "commit" then .object.sha else empty end')
if [[ ! "$ref" =~ ^[0-9a-f]{40}$ ]]; then
  echo "Draft release ${TARGET_TAG} must have a lightweight tag pointing to a commit." >&2
  exit 1
fi
{
  echo "state=draft"
  echo "ref=$ref"
} >> "$GITHUB_OUTPUT"
