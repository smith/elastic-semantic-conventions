#!/usr/bin/env bash
set -euo pipefail

site=build/pages
inputs=build/pages-inputs
mkdir -p "$site/schemas" "$site/docs" "$site/assets" "$inputs"
touch "$site/.nojekyll"
cp templates/registry/html/style.css.j2 "$site/assets/site.css"

mode=${PAGES_MODE:-release}
if [[ "$mode" != release && "$mode" != preview ]]; then
  echo "Unexpected Pages mode: ${mode}" >&2
  exit 1
fi
if [[ ! "$TARGET_TAG" =~ ^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$ ]]; then
  echo "Invalid registry version: ${TARGET_TAG}" >&2
  exit 1
fi
releases=$(gh api --paginate "repos/${GITHUB_REPOSITORY}/releases?per_page=100" \
  --jq '.[] | select(.draft == false and .prerelease == false and (.tag_name | test("^(0|[1-9][0-9]*)\\.(0|[1-9][0-9]*)\\.(0|[1-9][0-9]*)$"))) | .tag_name')
if [[ "$mode" == preview && -n "$releases" ]]; then
  echo "Published releases exist; refusing to replace their Pages site with a preview." >&2
  exit 1
elif [[ "$mode" == preview ]]; then
  releases=$TARGET_TAG
elif [[ -z "$releases" ]] || ! grep -Fxq "$TARGET_TAG" <<< "$releases"; then
  echo "Published release ${TARGET_TAG} was not found." >&2
  exit 1
fi

cat > "$site/index.html" <<'EOF'
<!doctype html>
<html lang="en">
<head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1"><title>Elastic semantic conventions</title><link rel="stylesheet" href="assets/site.css"></head>
<body>
<a class="skip-link" href="#content">Skip to content</a>
<header class="site-header"><a class="brand" href="./"><img class="brand-mark" src="https://raw.githubusercontent.com/elastic/eui/c6cceecef2d593cfdac0ba991a3aff5cefd6ac31/packages/eui/src/components/icon/svgs/logo_elastic.svg" alt="" width="32" height="32"><span>Elastic semantic conventions</span></a></header>
<main id="content" class="landing">
<nav class="breadcrumbs" aria-label="Breadcrumb"><span>Home</span><span>/</span><span>Semantic conventions</span></nav>
<div class="page-header"><p class="eyebrow">Reference</p><h1>Elastic semantic conventions</h1><p class="lead">Explore field definitions from Elastic Common Schema, Elastic APM, and OpenTelemetry.</p></div>
EOF
while IFS= read -r version; do
  if [[ "$mode" == release ]]; then
    assets=$(gh release view "$version" --repo "$GITHUB_REPOSITORY" --json assets)
    if ! jq -e '[.assets[].name] as $a | ["ecs","apm","combined","otel-export"] | all(.[]; . as $n | [$n+"-manifest.yaml",$n+"-resolved.yaml",$n+"-docs.html"] | all(.[]; . as $f | $a | index($f) != null))' <<< "$assets" > /dev/null; then
      echo "Published release ${version} is missing Pages assets; refusing to discard older versions." >&2
      exit 1
    fi
    mkdir -p "$inputs/$version"
    gh release download "$version" --repo "$GITHUB_REPOSITORY" --dir "$inputs/$version" --clobber \
      --pattern '*-manifest.yaml' --pattern '*-docs.html'
    label="Published registry"
  else
    label="Unreleased preview"
  fi
  printf '<section class="release"><div class="release-heading"><h2>Version %s</h2><span>%s</span></div><div class="registry-grid">\n' "$version" "$label" >> "$site/index.html"
  for registry in ecs apm combined otel-export; do
    mkdir -p "$site/docs/$version/$registry"
    if [[ "$mode" == release ]]; then
      manifest="$inputs/$version/$registry-manifest.yaml"
      schema_url=$(sed -n 's/^schema_url: //p' "$manifest")
      if [[ "$schema_url" != https://*"/$registry/$version" || "$schema_url" == *$'\n'* ]] || \
         ! grep -Fxq "resolved_registry_uri: $registry-resolved.yaml" "$manifest"; then
        echo "Unexpected publication manifest for ${registry} ${version}." >&2
        exit 1
      fi
      mkdir -p "$site/schemas/$registry"
      sed "s|^resolved_registry_uri: .*|resolved_registry_uri: https://github.com/$GITHUB_REPOSITORY/releases/download/$version/$registry-resolved.yaml|" \
        "$manifest" > "$site/schemas/$registry/$version"
      cp "$inputs/$version/$registry-docs.html" "$site/docs/$version/$registry/index.html"
    else
      cp "build/docs/$registry/index.html" "$site/docs/$version/$registry/index.html"
    fi
    case "$registry" in
      ecs) title="Elastic Common Schema"; description="ECS fields and definitions." ;;
      apm) title="Elastic APM"; description="Elastic APM document fields." ;;
      combined) title="Combined registry"; description="ECS, APM, and OpenTelemetry together." ;;
      otel-export) title="OpenTelemetry"; description="OpenTelemetry attributes and signals used by the combined registry." ;;
    esac
    printf '<article class="registry-card"><h3>%s</h3><p>%s</p><div class="card-links"><a href="docs/%s/%s/">View reference &rarr;</a>' \
      "$title" "$description" "$version" "$registry" >> "$site/index.html"
    if [[ "$mode" == release ]]; then
      printf '<span>/</span><a href="schemas/%s/%s">Manifest</a>' "$registry" "$version" >> "$site/index.html"
    fi
    printf '</div></article>\n' >> "$site/index.html"
  done
  printf '</div></section>\n' >> "$site/index.html"
done <<< "$releases"
printf '<footer class="footer">Generated with Weaver</footer></main></body></html>\n' >> "$site/index.html"
