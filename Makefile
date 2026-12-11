# Release tags v9.6.0 and v1.23.0, pinned to their commit IDs.
ECS_VERSION ?= 9.6.0
ECS_REV ?= 275f65aabcd2c9ffbb6d6fd47b4e8f60d3145662
APM_VERSION ?= 1.23.0
APM_REV ?= a5b34163363bcef1f0466eba54726d8f2e6b5240
REGISTRY_VERSION ?= 0.1.0
# Temporary override: Weaver 0.29 cannot resolve ECS 9.6.0's OTel 1.44.0.
OTEL_VERSION ?= 1.45.0
OTEL_REV ?= fb30ca17193b551473b1f43c315482918ab6987c
SCHEMA_BASE ?= https://smith.github.io/elastic-semantic-conventions/schemas
INPUTS := build/inputs
ECS_FILE := $(INPUTS)/ecs-$(ECS_REV)/ecs_flat.yml
ECS_FIELD_SETS := $(INPUTS)/ecs-$(ECS_REV)/ecs_nested.yml
ECS_OTEL_FILE := $(INPUTS)/ecs-$(ECS_REV)/otel-semconv-version
APM_DIR := $(INPUTS)/apm-data-$(APM_REV)
APM_SPEC_DIR := $(APM_DIR)/input/elasticapm/docs/spec/v2
OTEL_DIR := $(INPUTS)/semantic-conventions-$(OTEL_REV)/model
OTEL_REMOTE := https://github.com/open-telemetry/semantic-conventions.git@$(OTEL_REV)[model]

.PHONY: all generate docs check test source-versions lookup-table
all: generate

$(ECS_FILE):
	mkdir -p $(dir $@)
	curl --fail --location --retry 2 -o $@.tmp https://raw.githubusercontent.com/elastic/ecs/$(ECS_REV)/generated/ecs/ecs_flat.yml
	mv $@.tmp $@

$(ECS_FIELD_SETS):
	mkdir -p $(dir $@)
	curl --fail --location --retry 2 -o $@.tmp https://raw.githubusercontent.com/elastic/ecs/$(ECS_REV)/generated/ecs/ecs_nested.yml
	mv $@.tmp $@

$(ECS_OTEL_FILE):
	mkdir -p $(dir $@)
	curl --fail --location --retry 2 -o $@.tmp https://raw.githubusercontent.com/elastic/ecs/$(ECS_REV)/otel-semconv-version
	mv $@.tmp $@

$(OTEL_DIR)/manifest.yaml:
	mkdir -p $(INPUTS)
	curl --fail --location --retry 2 -o $(INPUTS)/otel-$(OTEL_REV).tar.gz.tmp https://codeload.github.com/open-telemetry/semantic-conventions/tar.gz/$(OTEL_REV)
	tar -xzf $(INPUTS)/otel-$(OTEL_REV).tar.gz.tmp -C $(INPUTS)
	rm $(INPUTS)/otel-$(OTEL_REV).tar.gz.tmp

$(APM_DIR)/model/modeljson/internal/document.go:
	mkdir -p $(INPUTS)
	curl --fail --location --retry 2 -o $(INPUTS)/apm-data.tar.gz.tmp https://codeload.github.com/elastic/apm-data/tar.gz/$(APM_REV)
	tar -xzf $(INPUTS)/apm-data.tar.gz.tmp -C $(INPUTS)
	rm $(INPUTS)/apm-data.tar.gz.tmp

generate: $(ECS_FILE) $(ECS_FIELD_SETS) $(ECS_OTEL_FILE) $(APM_DIR)/model/modeljson/internal/document.go $(OTEL_DIR)/manifest.yaml
	weaver registry package --v2 -r $(OTEL_DIR) -o build/otel-package --resolved-registry-uri resolved.yaml
	@actual=$$(sed 's/^v//' $(ECS_OTEL_FILE) | tr -d '\r\n'); \
	go run . -ecs $(ECS_FILE) -ecs-field-sets $(ECS_FIELD_SETS) -apm $(APM_DIR)/model/modeljson/internal -apm-spec $(APM_SPEC_DIR) -registry-version $(REGISTRY_VERSION) -ecs-version $(ECS_VERSION) -apm-version $(APM_VERSION) -ecs-otel-version "$$actual" -otel-version $(OTEL_VERSION) -otel-registry '$(OTEL_REMOTE)' -otel-resolved build/otel-package/resolved.yaml -schema-base "$(SCHEMA_BASE)" -registries-out build/registries
	weaver registry package --v2 -r build/registries/ecs -o build/packages/ecs --resolved-registry-uri ecs-resolved.yaml
	weaver registry package --v2 -r build/registries/apm -o build/packages/apm --resolved-registry-uri apm-resolved.yaml
	cp build/packages/ecs/resolved.yaml build/packages/ecs/ecs-resolved.yaml
	cp build/packages/apm/resolved.yaml build/packages/apm/apm-resolved.yaml
	printf '[resolve.schema_url_overrides]\n"https://opentelemetry.io/schemas/$(OTEL_VERSION)" = "build/otel-package"\n"$(SCHEMA_BASE)/ecs/$(REGISTRY_VERSION)" = "build/packages/ecs"\n"$(SCHEMA_BASE)/apm/$(REGISTRY_VERSION)" = "build/packages/apm"\n"$(SCHEMA_BASE)/otel-export/$(REGISTRY_VERSION)" = "build/packages/otel-export"\n' > build/weaver.toml
	weaver registry package --v2 --config build/weaver.toml -r build/registries/otel-export -o build/packages/otel-export --resolved-registry-uri otel-export-resolved.yaml
	cp build/packages/otel-export/resolved.yaml build/packages/otel-export/otel-export-resolved.yaml
	weaver registry package --v2 --config build/weaver.toml -r build/registries/combined -o build/packages/combined --resolved-registry-uri combined-resolved.yaml
	cp build/packages/combined/resolved.yaml build/packages/combined/combined-resolved.yaml
	weaver registry check --v2 --config build/weaver.toml -r build/packages/combined

docs:
	sed 's|= "build/|= "../build/|' build/weaver.toml > build/.weaver.toml
	@cd build && mkdir -p docs && for registry in ecs apm combined otel-export; do \
		{ printf 'params:\n'; sed 's/^/  /' "packages/$$registry/manifest.yaml"; } > "docs/$$registry-params.yaml" || exit $$?; \
		weaver registry generate --v2 -r "packages/$$registry" -t ../templates/registry --params "docs/$$registry-params.yaml" -D "registry=$$registry" -D "version=$(REGISTRY_VERSION)" html "docs/$$registry" || exit $$?; \
	done

check:
	weaver registry check --v2 --config build/weaver.toml -r build/packages/combined

lookup-table: generate
	go run . lookup -registry build/packages/combined -out build/semantic_conventions.ndjson $(if $(ELASTICSEARCH_URL),-elasticsearch-url "$(ELASTICSEARCH_URL)")

test:
	go test ./...

source-versions:
	@echo "registry_version=$(REGISTRY_VERSION)"
	@echo "ecs_version=$(ECS_VERSION)"
	@echo "ecs_sha=$(ECS_REV)"
	@echo "apm_version=$(APM_VERSION)"
	@echo "apm_sha=$(APM_REV)"
	@echo "otel_version=$(OTEL_VERSION)"
	@echo "otel_sha=$(OTEL_REV)"
