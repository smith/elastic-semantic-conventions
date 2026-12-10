# Elastic semantic conventions

Generate separate Weaver **definition/2** registries for Elastic Common Schema
(ECS) and Elastic APM's Elasticsearch document model, and a combined registry
that depends on both and OpenTelemetry. Each has a **resolved/2.0** package.

## Generate

Requirements: Go 1.22 or later, `curl`, `tar`, `make`, and Weaver 0.29.0.
The first run downloads pinned public source revisions and Go dependencies:

```sh
make generate
make docs
make test
```

Outputs:

- `build/registries/{ecs,apm,combined}/`: separate v2 definition registries.
- `build/packages/{ecs,apm,combined}/`: resolved schemas and publication
  manifests for each registry.
- `build/otel-package/`: the locally resolved OTel dependency.
- `build/registries/otel-export/` and `build/packages/otel-export/`: a helper
  registry that exports OTel attributes for the combined catalog.
- `build/weaver.toml`: a local Weaver dependency-location override. Use
  `--config build/weaver.toml` to load the combined registry.
- `build/docs/{ecs,apm,combined,otel-export}/`: Weaver-generated HTML documentation.

The documentation includes a client-side attribute filter and embeds its styles.
The Elastic logo is loaded from the pinned Elastic UI source on GitHub.
Each registry's introductory text comes from the `description` in its
generated publication manifest. Change the descriptions in `generateRegistries`
in `main.go`, then regenerate the registries and documentation.

The current inputs are ECS **9.6.0** and **apm-data 1.23.0**, pinned to
the release commits in the Makefile. All three registries are released together
as `0.1.0`; their distinct identities end in `/ecs/0.1.0`, `/apm/0.1.0`, and
`/combined/0.1.0`. Each version appears in its definition manifest, package manifest,
and resolved schema as the final component of the schema URL. The default base
is `https://smith.github.io/elastic-semantic-conventions/schemas`; these URLs
will become available after the corresponding release and Pages deployment.
Set your own schema URL base when generating for another site:

```sh
make generate SCHEMA_BASE=https://your-domain.example/schemas/elastic
```

Weaver's v2 definition format is alpha; the warning during generation is
expected. The combined registry imports source-specific public field groups and
OTel attributes and signals. Attributes and signals explicitly marked
`dependency_resolution.exclude` upstream are not imported.

To update the default sources, update **both** release versions and their
corresponding immutable commit IDs in the Makefile. The ECS input cache is
keyed by commit so changing the pin cannot silently reuse the old schema.
The Makefile accepts `ECS_VERSION`, `ECS_REV`, `APM_VERSION`, `APM_REV`,
`OTEL_VERSION`, `OTEL_REV`, and `REGISTRY_VERSION` as overrides. Always supply
each version with its corresponding commit; the generator cannot verify that
manually supplied versions match their inputs.
To use local inputs instead, specify the versions that actually produced
those files; the generator cannot verify arbitrary local files against their
release tags:

```sh
go run . -ecs /path/to/ecs_flat.yml \
  -apm /path/to/apm-data/model/modeljson/internal \
  -apm-spec /path/to/apm-data/input/elasticapm/docs/spec/v2 \
  -ecs-version 9.6.0 -apm-version 1.23.0 \
  -registry-version 0.1.0 -ecs-otel-version 1.44.0 \
  -otel-version 1.45.0 -otel-registry /path/to/otel/model \
  -otel-resolved /path/to/otel/resolved.yaml \
  -schema-base https://smith.github.io/elastic-semantic-conventions/schemas \
  -registries-out build/registries
```

The generator writes a `manifest.yaml` for each registry. Versions must be release versions in
`MAJOR.MINOR.PATCH` form.

## Website preview

The Pages preview workflow builds and deploys documentation from the default
branch without publishing a registry release. It labels the site as an
unreleased preview and does not expose schema manifests. Configure Settings >
Pages to use **GitHub Actions** as the source. When stable releases exist, the
preview workflow refuses to deploy so it cannot overwrite their versioned site;
use the release workflow to update Pages instead.

## Automated releases

The release workflow is currently **disabled** in GitHub; re-enable it after
the updated workflow is merged. Scheduled runs build candidate artifacts from
the latest stable ECS and apm-data tags every six hours, without publishing or
assigning a new version. Review the result, update the source pins and independent
registry version in the Makefile, and start the workflow manually to release
those reviewed pins. The workflow must be on the default branch and GitHub
Actions must be enabled. In repository Settings > Pages, select **GitHub Actions**
as the build and deployment source. The release job uses `contents: write`;
the Pages deployment uses `pages: write` and `id-token: write`.

The tag is the independent registry version, for example `0.1.0`. Release
notes record the ECS, APM and OTel commits, ECS's OTel pin, and Weaver version.
The assets are:

- For each of `ecs`, `apm`, `combined`, and the `otel-export` helper: `<name>.yaml`,
  `<name>-definition-manifest.yaml`, `<name>-manifest.yaml`, and
  `<name>-resolved.yaml`, plus Weaver-generated `<name>-docs.html`.
- `otel-manifest.yaml` and `otel-resolved.yaml`: the pre-resolved OTel
  dependency needed by Weaver's schema URL override.

The workflow derives the Pages hostname and repository path from the GitHub
repository, then stages all stable release versions together so older schema
URLs and documentation remain available. For example, the intended Pages site
is `https://smith.github.io/elastic-semantic-conventions/`; its schema identity
for APM 0.1.0 ends in `/schemas/apm/0.1.0` and its documentation is at
`/docs/0.1.0/apm/`. The version-ending schema URLs serve Weaver publication
manifests, which reference resolved schemas in the corresponding release.

Moving a repository changes the default Pages hostname and therefore the
identity of future releases. Existing release manifests retain their original
identities; preserving those URLs requires keeping the original hostname
available. The new Pages site also exposes the older manifests as aliases.

To load the published combined package, consumers of Weaver 0.29 must configure
its dependency locations explicitly. Its resolver cannot currently load
version-ending dependency URLs directly. Replace the repository and version below:

```toml
[resolve.schema_url_overrides]
"https://opentelemetry.io/schemas/1.45.0" = "https://github.com/<owner>/<repo>/releases/download/0.1.0/otel-manifest.yaml"
"https://<owner>.github.io/<repo>/schemas/ecs/0.1.0" = "https://github.com/<owner>/<repo>/releases/download/0.1.0/ecs-manifest.yaml"
"https://<owner>.github.io/<repo>/schemas/apm/0.1.0" = "https://github.com/<owner>/<repo>/releases/download/0.1.0/apm-manifest.yaml"
"https://<owner>.github.io/<repo>/schemas/otel-export/0.1.0" = "https://github.com/<owner>/<repo>/releases/download/0.1.0/otel-export-manifest.yaml"
```

Then pass the configuration with `--config` and use the release's
`combined-manifest.yaml` or the Pages `/schemas/combined/0.1.0` URL as the
registry. Downstream definitions that reference OTel
attributes should also explicitly declare the OTel dependency.

Already-published releases are not rebuilt or overwritten. A failed upload
leaves a draft that the next run can resume using the original generator commit
and upstream commits. If an existing tag has no release, its source commits
do not match, or a published release is missing assets, the workflow fails
instead of silently replacing anything; inspect and resolve the conflict
before rerunning. Scheduled runs only track the latest pair.
Pages staging fails rather than omit a stable release if its required schema or
documentation assets are missing. Rerunning the workflow after a failed Pages
deployment can redeploy an already published matching release.

## OpenTelemetry semantic conventions

[ECS 9.6.0 pins OTel semconv v1.44.0](https://github.com/elastic/ecs/blob/v9.6.0/otel-semconv-version)
for its [alignment documentation and validation](https://github.com/elastic/ecs/blob/v9.6.0/scripts/docs/otel-integration.md).
The Makefile reads this pin from the selected ECS commit. **Temporary override:**
the generated registry depends on OTel **1.45.0**, because Weaver 0.29.0 cannot
resolve 1.44.0 in v2 mode. Both versions are recorded in the definition
manifest. Remove the override and use the ECS pin once Weaver supports it.
That is an alignment reference, not a claim that every ECS field is an OTel
attribute. ECS's per-field OTel mappings are preserved verbatim in the
`elastic.ecs.otel` annotation on each generated ECS attribute, including their
relation, target, stability, and notes. These mappings are not span refinements:
some describe metrics or OTLP fields, and a related or conflicting field is not
necessarily interchangeable with an OTel attribute.

[apm-data 1.23.0's OTLP trace converter](https://github.com/elastic/apm-data/blob/v1.23.0/input/otlp/traces.go)
imports individual OTel Go semantic-convention packages from multiple versions,
including v1.12.0, v1.25.0, v1.27.0, and v1.33.0, to handle different field
names. These imports do not designate one semconv version for the APM document
schema or guarantee complete support for those versions. The
[OTel Go module dependency](https://github.com/elastic/apm-data/blob/v1.23.0/go.mod)
is a library version, not that schema's semantic-convention version. This
registry's OTel dependency is chosen independently of those library imports.

## Mapping and limitations

- ECS and APM field definitions retain their own types and descriptions. The
  combined catalog can contain the same key from multiple sources with
  different provenance or types. Use the `elastic.ecs.fields` and
  `elastic.apm.fields` groups to distinguish them; a bare attribute reference
  may be ambiguous.
- The Elasticsearch document fields `@timestamp` and `_doc_count` are
  excluded from the generated ECS and APM registries.
- APM fields are discovered from JSON tags reachable from
  `modeljson.Document`, not from the APM intake protocol.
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
  Definitions use `development` stability. ECS descriptions are retained.
  Descriptions come from the corresponding pinned APM intake specification
  where supported decoder mappings identify equivalent document fields; the
  source is recorded in `elastic.apm.description_source` and linked to the
  versioned `elastic/apm-data` GitHub source file in generated documentation.
  The JSON pointer is shown next to the link. Other APM
  descriptions remain placeholders: intake paths and document fields are not
  generally equivalent.
  The conversion does not invent metrics, spans, events, units, or
  signal-specific requirements.

## Sources and attribution

ECS's [generated field inventory](https://github.com/elastic/ecs/tree/main/generated/ecs)
and [APM's document model](https://github.com/elastic/apm-data/tree/main/model/modeljson/internal)
are Apache-2.0 licensed. ECS copyright 2018-2021 Elasticsearch B.V.;
see its [NOTICE](https://github.com/elastic/ecs/blob/main/NOTICE.txt) and
[license](https://github.com/elastic/ecs/blob/main/LICENSE.txt). See also the
[APM data license](https://github.com/elastic/apm-data/blob/main/LICENSE).
