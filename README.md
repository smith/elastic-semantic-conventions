# Elastic semantic conventions

Generate a Weaver semantic convention **definition/2** registry and a
**resolved/2.0** package from Elastic Common Schema (ECS) and Elastic APM's
Elasticsearch document model.

## Generate

Requirements: Go 1.22 or later, `curl`, `tar`, `make`, and Weaver 0.29.0.
The first run downloads pinned public source revisions and Go dependencies:

```sh
make generate
make test
```

Outputs:

- `build/registry/elastic.yaml`: v2 definition for use with Weaver, alongside
  `build/registry/manifest.yaml`.
- `build/package/resolved.yaml`: Weaver's resolved v2 schema.
- `build/package/manifest.yaml`: publication manifest, referencing
  `resolved.yaml` relative to itself. `build/package` can be used as a Weaver
  registry; `build/registry` is the editable definition registry.

The current inputs are ECS **9.6.0** and **apm-data 1.23.0**, pinned to
the release commits in the Makefile. The registry version is
`9.6.0+apm1.23.0`; it appears in the definition manifest, package manifest,
and resolved schema as the final component of the schema URL. The default
URL uses the intentionally non-resolving `example.invalid` domain. Set your
own schema URL base before publishing:

```sh
make generate SCHEMA_BASE=https://your-domain.example/schemas/elastic
```

In Semantic Versioning, the `+apm...` portion is build metadata and does
**not** affect version precedence: `9.6.0+apm1.23.0` and
`9.6.0+apm1.24.0` compare equal for ordering, even though their full schema
URLs differ. Do not rely on SemVer ordering to select an APM version.

Weaver's v2 definition format is alpha; the warning during generation is
expected. For a remote publication, generate a package with
`weaver registry package --v2 -r build/registry -o <directory>
--resolved-registry-uri <published-resolved-url>` and publish both package
files at their intended locations.

To update the default sources, update **both** release versions and their
corresponding immutable commit IDs in the Makefile. The ECS input cache is
keyed by commit so changing the pin cannot silently reuse the old schema.
The Makefile also accepts `ECS_VERSION`, `ECS_REV`, `APM_VERSION`, and `APM_REV`
as overrides. Always supply each version with its corresponding commit; the
generator cannot verify that manually supplied versions match their inputs.
To use local inputs instead, specify the versions that actually produced
those files; the generator cannot verify arbitrary local files against their
release tags:

```sh
go run . -ecs /path/to/ecs_flat.yml \
  -apm /path/to/apm-data/model/modeljson/internal \
  -ecs-version 9.6.0 -apm-version 1.23.0 \
  -schema-base https://example.invalid/elastic-semconv \
  -out build/registry/elastic.yaml
weaver registry package --v2 -r build/registry -o build/package \
  --resolved-registry-uri resolved.yaml
```

The generator writes `manifest.yaml` next to the definition file; don't use
that name for the definition. Versions must be release versions in
`MAJOR.MINOR.PATCH` form.

## Automated releases

The GitHub Actions release workflow checks the upstream Git tags every six
hours and can also be started manually from the Actions tab. It selects the
highest stable `vMAJOR.MINOR.PATCH` tag from each repository, resolves each
tag to its commit, then tests and generates the registry for that pair.
Prereleases and intermediate versions between checks are not published.
The workflow must be on the default branch and GitHub Actions must be enabled.
It uses the repository's `GITHUB_TOKEN` with `contents: write` for releases.

Each new pair creates a Git tag and release named, for example,
`9.6.0+apm1.23.0`. Release notes record both upstream commits and the Weaver
version. The assets are:

- `resolved.yaml` and `manifest.yaml`: the resolved schema and Weaver
  publication manifest. The schema URL is the GitHub Release URL for
  `resolved.yaml`; the manifest references it relatively.
- `elastic.yaml` and `definition-manifest.yaml`: the source definition and its
  manifest. When using them as a local registry, rename the latter to
  `manifest.yaml` in the same directory.

For example, after a release is published, a Weaver consumer can reference
`https://github.com/<owner>/<repo>/releases/download/<version>/manifest.yaml`.
URLs are derived from the repository running the workflow; moving the project
changes the schema URLs for future releases.

Already-published releases are not rebuilt or overwritten. A failed upload
leaves a draft that the next run can resume using the original generator commit
and upstream commits, provided that pair is still the latest. If an existing
tag has no release, an upstream tag has
been moved, or a published release is missing assets, the workflow fails
instead of silently replacing anything; inspect and resolve the conflict
before rerunning. Scheduled runs only track the latest pair and cannot
backfill older combinations.

## OpenTelemetry semantic conventions

[ECS 9.6.0 pins OTel semconv v1.44.0](https://github.com/elastic/ecs/blob/v9.6.0/otel-semconv-version)
for its [alignment documentation and validation](https://github.com/elastic/ecs/blob/v9.6.0/scripts/docs/otel-integration.md).
That is an alignment reference, not a claim that every ECS field is an OTel
attribute. ECS also includes per-field OTel mapping information, which this
generator currently does not export.

[apm-data 1.23.0's OTLP trace converter](https://github.com/elastic/apm-data/blob/v1.23.0/input/otlp/traces.go)
imports individual OTel Go semantic-convention packages from multiple versions,
including v1.12.0, v1.25.0, v1.27.0, and v1.33.0, to handle different field
names. These imports do not designate one semconv version for the APM document
schema or guarantee complete support for those versions. The
[OTel Go module dependency](https://github.com/elastic/apm-data/blob/v1.23.0/go.mod)
is a library version, not that schema's semantic-convention version. This
registry does not currently declare an OTel semconv dependency.

## Mapping and limitations

- ECS's generated flat inventory is the authority for overlapping field names,
  descriptions, and types. The original ECS type and an overlapping APM type
  are preserved in annotations. APM-only fields are discovered from JSON tags
  reachable from `modeljson.Document`, not from the APM intake protocol.
- ECS `normalize: [array]` becomes a primitive array type; dates, IPs, and
  keyword/text fields become strings; numeric fields become `int` or `double`.
  Object, nested, flattened and geographic values become `any`. Elasticsearch
  allows multiple values more broadly than ECS's explicit array normalization,
  and unsigned integers can exceed the range of an OTLP integer.
- APM static object fields are flattened using their JSON names. Primitive
  arrays retain their type. Maps, arrays of objects, recursive references, and
  types with custom JSON serialization are represented as `any` rather than
  guessing their contents. In particular, fields *inside* those complex
  values and dynamically named metrics or labels are not individually
  enumerated. The generator fails on unknown ECS or Go types.
- This is a field catalog, not a claim that Elasticsearch document fields are
  OTLP span attributes or that APM document models cover every APM field.
  Definitions use `development` stability; APM descriptions are placeholders,
  because the model's JSON tags do not provide field descriptions. ECS
  descriptions are retained. The conversion does not invent metrics, spans,
  events, units, or signal-specific requirements.

## Sources and attribution

ECS's [generated field inventory](https://github.com/elastic/ecs/tree/main/generated/ecs)
and [APM's document model](https://github.com/elastic/apm-data/tree/main/model/modeljson/internal)
are Apache-2.0 licensed. ECS copyright 2018-2021 Elasticsearch B.V.;
see its [NOTICE](https://github.com/elastic/ecs/blob/main/NOTICE.txt) and
[license](https://github.com/elastic/ecs/blob/main/LICENSE.txt). See also the
[APM data license](https://github.com/elastic/apm-data/blob/main/LICENSE).
