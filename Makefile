# Release tags v9.6.0 and v1.23.0, pinned to their commit IDs.
ECS_VERSION ?= 9.6.0
ECS_REV ?= 275f65aabcd2c9ffbb6d6fd47b4e8f60d3145662
APM_VERSION ?= 1.23.0
APM_REV ?= a5b34163363bcef1f0466eba54726d8f2e6b5240
SCHEMA_BASE ?= https://example.invalid/elastic-semconv
SCHEMA_SUFFIX ?=
INPUTS := build/inputs
ECS_FILE := $(INPUTS)/ecs-$(ECS_REV)/ecs_flat.yml
APM_DIR := $(INPUTS)/apm-data-$(APM_REV)

.PHONY: all generate check test
all: generate

$(ECS_FILE):
	mkdir -p $(dir $@)
	curl --fail --location --retry 2 -o $@.tmp https://raw.githubusercontent.com/elastic/ecs/$(ECS_REV)/generated/ecs/ecs_flat.yml
	mv $@.tmp $@

$(APM_DIR)/model/modeljson/internal/document.go:
	mkdir -p $(INPUTS)
	curl --fail --location --retry 2 -o $(INPUTS)/apm-data.tar.gz.tmp https://codeload.github.com/elastic/apm-data/tar.gz/$(APM_REV)
	tar -xzf $(INPUTS)/apm-data.tar.gz.tmp -C $(INPUTS)
	rm $(INPUTS)/apm-data.tar.gz.tmp

generate: $(ECS_FILE) $(APM_DIR)/model/modeljson/internal/document.go
	mkdir -p build/registry
	go run . -ecs $(ECS_FILE) -apm $(APM_DIR)/model/modeljson/internal -ecs-version $(ECS_VERSION) -apm-version $(APM_VERSION) -schema-base "$(SCHEMA_BASE)" -schema-suffix "$(SCHEMA_SUFFIX)" -out build/registry/elastic.yaml
	weaver registry check --v2 -r build/registry
	weaver registry package --v2 -r build/registry -o build/package --resolved-registry-uri resolved.yaml
	weaver registry check --v2 -r build/package

check:
	weaver registry check --v2 -r build/registry

test:
	go test ./...
