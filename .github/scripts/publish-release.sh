#!/usr/bin/env bash
set -euo pipefail

if [[ "$RELEASE_STATE" == new ]]; then
  gh release create "$TARGET_TAG" --repo "$GITHUB_REPOSITORY" --target "$GITHUB_SHA" \
    --draft --title "$TARGET_TAG" \
    --notes "$(printf 'ECS: %s\nECS commit: %s\nAPM data: %s\nAPM commit: %s\n\nWeaver: 0.29.0' "$ECS_VERSION" "$ECS_SHA" "$APM_VERSION" "$APM_SHA")"
elif [[ "$RELEASE_STATE" != draft ]]; then
  echo "Unexpected release state: ${RELEASE_STATE}" >&2
  exit 1
fi

release=$(gh release view "$TARGET_TAG" --repo "$GITHUB_REPOSITORY" --json isDraft,body)
if ! jq -e --arg ecs "ECS commit: ${ECS_SHA}" --arg apm "APM commit: ${APM_SHA}" \
  '.isDraft and ((.body // "" | split("\n")) as $lines | ($lines | index($ecs)) != null and ($lines | index($apm)) != null)' <<< "$release" > /dev/null; then
  echo "Release ${TARGET_TAG} is not a matching draft; refusing to upload." >&2
  exit 1
fi

gh release upload "$TARGET_TAG" --repo "$GITHUB_REPOSITORY" --clobber \
  build/registry/elastic.yaml build/release-assets/definition-manifest.yaml \
  build/package/manifest.yaml build/package/resolved.yaml
assets=$(gh release view "$TARGET_TAG" --repo "$GITHUB_REPOSITORY" --json isDraft,assets)
if ! jq -e '.isDraft and ([.assets[].name] | (index("resolved.yaml") != null and index("manifest.yaml") != null and index("elastic.yaml") != null and index("definition-manifest.yaml") != null))' <<< "$assets" > /dev/null; then
  echo "Release ${TARGET_TAG} is missing required assets; leaving it as a draft." >&2
  exit 1
fi
gh release edit "$TARGET_TAG" --repo "$GITHUB_REPOSITORY" --draft=false --latest
