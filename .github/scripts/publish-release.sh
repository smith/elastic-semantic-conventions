#!/usr/bin/env bash
set -euo pipefail

if [[ "$RELEASE_STATE" == new ]]; then
  gh release create "$TARGET_TAG" --repo "$GITHUB_REPOSITORY" --target "$GITHUB_SHA" \
    --draft --title "$TARGET_TAG" \
    --notes "$(printf 'ECS: %s\nECS commit: %s\nECS OTel alignment: %s\nAPM data: %s\nAPM commit: %s\nOTel dependency: %s\nOTel commit: %s\n\nWeaver: 0.29.0' "$ECS_VERSION" "$ECS_SHA" "$ECS_OTEL_VERSION" "$APM_VERSION" "$APM_SHA" "$OTEL_VERSION" "$OTEL_SHA")"
elif [[ "$RELEASE_STATE" != draft ]]; then
  echo "Unexpected release state: ${RELEASE_STATE}" >&2
  exit 1
fi

release=$(gh release view "$TARGET_TAG" --repo "$GITHUB_REPOSITORY" --json isDraft,body)
if ! jq -e --arg ecs "ECS commit: ${ECS_SHA}" --arg apm "APM commit: ${APM_SHA}" --arg otel "OTel commit: ${OTEL_SHA}" \
  '.isDraft and ((.body // "" | split("\n")) as $lines | ($lines | index($ecs)) != null and ($lines | index($apm)) != null and ($lines | index($otel)) != null)' <<< "$release" > /dev/null; then
  echo "Release ${TARGET_TAG} is not a matching draft; refusing to upload." >&2
  exit 1
fi

gh release upload "$TARGET_TAG" --repo "$GITHUB_REPOSITORY" --clobber \
  build/release-assets/ecs.yaml build/release-assets/ecs-definition-manifest.yaml \
  build/release-assets/ecs-manifest.yaml build/release-assets/ecs-resolved.yaml \
  build/release-assets/apm.yaml build/release-assets/apm-definition-manifest.yaml \
  build/release-assets/apm-manifest.yaml build/release-assets/apm-resolved.yaml \
  build/release-assets/combined.yaml build/release-assets/combined-definition-manifest.yaml \
  build/release-assets/combined-manifest.yaml build/release-assets/combined-resolved.yaml \
  build/release-assets/otel-export.yaml build/release-assets/otel-export-definition-manifest.yaml \
  build/release-assets/otel-export-manifest.yaml build/release-assets/otel-export-resolved.yaml \
  build/release-assets/ecs-docs.html build/release-assets/apm-docs.html \
  build/release-assets/combined-docs.html build/release-assets/otel-export-docs.html \
  build/release-assets/otel-manifest.yaml build/release-assets/otel-resolved.yaml
assets=$(gh release view "$TARGET_TAG" --repo "$GITHUB_REPOSITORY" --json isDraft,assets)
if ! jq -e '.isDraft and ([.assets[].name] as $a | (["ecs","apm","combined","otel-export"] | map(. as $n | [$n+".yaml",$n+"-definition-manifest.yaml",$n+"-manifest.yaml",$n+"-resolved.yaml",$n+"-docs.html"]) | add) + ["otel-manifest.yaml","otel-resolved.yaml"] | all(.[]; . as $n | $a | index($n) != null))' <<< "$assets" > /dev/null; then
  echo "Release ${TARGET_TAG} is missing required assets; leaving it as a draft." >&2
  exit 1
fi
gh release edit "$TARGET_TAG" --repo "$GITHUB_REPOSITORY" --draft=false --latest
