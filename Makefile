override DEV_DIR := .lattice-dev
DEV_HANDLE ?= $(shell id -un | tr '[:upper:]' '[:lower:]' | tr -cs 'a-z0-9-' '-' | sed 's/^-//;s/-$$//')
DEV_PUBLISHER ?= dev.$(DEV_HANDLE)
DEVPLUGIN ?= go run github.com/LatticeNet/lattice-server/tools/devplugin@f98fe94e31da86296c7aa9b5bdb97d6e1f7a51c5
override DEV_SEED := $(DEV_DIR)/publisher.seed
override DEV_TRUST := $(DEV_DIR)/plugin-trust.local.json
override DEV_BUNDLE := $(DEV_DIR)/reference-plugin.tar.gz
override DEV_UI_BUNDLE := $(DEV_DIR)/ui-domain-plugin.tar.gz
override DEV_MANIFEST := $(DEV_DIR)/manifest.dev.json

# Pinned toolchains for reproducible container builds (part of the signed byte contract).
CONTAINER_RUNTIME ?= docker
GO_BUILDER_IMAGE ?= golang:1.26.11-bookworm
NODE_BUILDER_IMAGE ?= node:22-bookworm-slim
GOTOOLCHAIN ?= go1.26.11
GOWORK ?= off

# Two-tier v3 release signing inputs (keep offline Root Key outside CI and repo).
# Issue a scoped SigningCertificate offline with the Root Key, then sign release
# manifests with the rotatable Subkey inside the release ceremony.
SIGNING_MANIFEST ?= manifest.json
SIGNING_ARTIFACT ?= $(DEV_BUNDLE)
SIGNING_CERT ?=
SUBKEY_SEED ?=
SIGNING_OUTPUT ?= $(DEV_DIR)/manifest.signed.json

.PHONY: help test test-scaffolds dev-key dev-bundle dev-ui-bundle dev-plugin reproducible-bundle verify-reproducible print-v3-signing-flow

help:
	@printf '%s\n' \
	  'Targets:' \
	  '  test                   Run Go unit, conformance, and v3 taxonomy tests' \
	  '  test-scaffolds         Validate scaffolds/{ui-domain,sandbox-engine,connector} manifests' \
	  '  dev-key                Generate local dev.<handle> seed and trust file in .lattice-dev/' \
	  '  dev-bundle             Build local sandbox-engine/connector bundle (.lattice-dev/reference-plugin.tar.gz)' \
	  '  dev-ui-bundle          Build local Type-1 ui-domain bundle (no subprocess binary)' \
	  '  dev-plugin             Build local bundle and sign .lattice-dev/manifest.dev.json' \
	  '  reproducible-bundle    Build deterministic bundle inside pinned Linux containers' \
	  '  verify-reproducible    Build twice in pinned containers and assert byte-identical SHA-256' \
	  '  print-v3-signing-flow  Print the v3 two-tier signing checklist (Offline Root -> SigningCertificate Subkey)'

test:
	(cd system-go && GOTOOLCHAIN=$(GOTOOLCHAIN) GOWORK=$(GOWORK) go test -race ./...)
	(cd tools/pluginpack && GOTOOLCHAIN=$(GOTOOLCHAIN) GOWORK=$(GOWORK) go test -race ./...)

test-scaffolds:
	(cd system-go && GOTOOLCHAIN=$(GOTOOLCHAIN) GOWORK=$(GOWORK) go test -v -run 'TestScaffoldManifests|TestV3Taxonomy|TestConnectorFactBatch|TestRootManifest' ./...)

dev-key:
	$(DEVPLUGIN) keygen -publisher "$(DEV_PUBLISHER)" -seed "$(DEV_SEED)" -trust "$(DEV_TRUST)"

dev-bundle:
	mkdir -p "$(DEV_DIR)"
	set -eu; \
	stage=$$(mktemp -d "$(DEV_DIR)/bundle.XXXXXX"); \
	trap 'rm -rf "$$stage"' EXIT; \
	mkdir -p "$$stage/bin/linux-amd64" "$$stage/bin/linux-arm64" "$$stage/ui"; \
	(cd system-go && GOTOOLCHAIN=$(GOTOOLCHAIN) GOWORK=$(GOWORK) GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go build -trimpath -buildvcs=false -o "../$$stage/bin/linux-amd64/plugin" .); \
	(cd system-go && GOTOOLCHAIN=$(GOTOOLCHAIN) GOWORK=$(GOWORK) GOOS=linux GOARCH=arm64 CGO_ENABLED=0 go build -trimpath -buildvcs=false -o "../$$stage/bin/linux-arm64/plugin" .); \
	(cd ui && npm run build); \
	cp -R ui/dist/. "$$stage/ui"; \
	(cd tools/pluginpack && GOTOOLCHAIN=$(GOTOOLCHAIN) GOWORK=$(GOWORK) go run ./cmd/pluginpack -source "../../$$stage" -output "../../$(DEV_BUNDLE)")

dev-ui-bundle:
	mkdir -p "$(DEV_DIR)"
	set -eu; \
	stage=$$(mktemp -d "$(DEV_DIR)/ui-bundle.XXXXXX"); \
	trap 'rm -rf "$$stage"' EXIT; \
	mkdir -p "$$stage/ui"; \
	(cd ui && npm run build && npm run verify:build); \
	cp -R ui/dist/. "$$stage/ui"; \
	(cd tools/pluginpack && GOTOOLCHAIN=$(GOTOOLCHAIN) GOWORK=$(GOWORK) go run ./cmd/pluginpack -source "../../$$stage" -output "../../$(DEV_UI_BUNDLE)")

dev-plugin: dev-bundle
	$(DEVPLUGIN) sign -publisher "$(DEV_PUBLISHER)" -seed "$(DEV_SEED)" -manifest manifest.json -artifact "$(DEV_BUNDLE)" -output "$(DEV_MANIFEST)"

# Reproducible Linux container build: builds Go runtime binaries and Vite UI in
# pinned Linux images, then packs a deterministic tar.gz with tools/pluginpack.
reproducible-bundle:
	mkdir -p "$(DEV_DIR)"
	set -eu; \
	stage=$$(mktemp -d "$(DEV_DIR)/repro.XXXXXX"); \
	trap 'rm -rf "$$stage"' EXIT; \
	mkdir -p "$$stage/bin/linux-amd64" "$$stage/bin/linux-arm64" "$$stage/ui"; \
	$(CONTAINER_RUNTIME) run --rm -v "$$PWD:/src" -w /src/system-go -e CGO_ENABLED=0 -e GOWORK=off $(GO_BUILDER_IMAGE) \
	  sh -eu -c 'GOOS=linux GOARCH=amd64 go build -trimpath -buildvcs=false -o "/src/$$1/bin/linux-amd64/plugin" . && GOOS=linux GOARCH=arm64 go build -trimpath -buildvcs=false -o "/src/$$1/bin/linux-arm64/plugin" .' -- "$$stage"; \
	$(CONTAINER_RUNTIME) run --rm -v "$$PWD:/src" -w /src/ui -e GITHUB_TOKEN="$${GITHUB_TOKEN:-}" $(NODE_BUILDER_IMAGE) \
	  sh -eu -c 'npm ci && npm run build && npm run verify:build'; \
	cp -R ui/dist/. "$$stage/ui"; \
	$(CONTAINER_RUNTIME) run --rm -v "$$PWD:/src" -w /src/tools/pluginpack -e GOWORK=off $(GO_BUILDER_IMAGE) \
	  go run ./cmd/pluginpack -source "/src/$$stage" -output "/src/$(DEV_BUNDLE)"

verify-reproducible:
	mkdir -p "$(DEV_DIR)"
	set -eu; \
	out1="$(DEV_DIR)/repro-1.tar.gz"; \
	out2="$(DEV_DIR)/repro-2.tar.gz"; \
	trap 'rm -f "$$out1" "$$out2"' EXIT; \
	$(MAKE) reproducible-bundle; cp "$(DEV_BUNDLE)" "$$out1"; \
	$(MAKE) reproducible-bundle; cp "$(DEV_BUNDLE)" "$$out2"; \
	cmp -s "$$out1" "$$out2"; \
	printf 'reproducible bundle verified: %s\n' "$$(shasum -a 256 "$$out1" | awk '{print $$1}')"

print-v3-signing-flow:
	@printf '%s\n' \
	  'Lattice v3 Two-Tier Signing Flow (Offline Root Key -> Scoped SigningCertificate Subkey):' \
	  '  1. Build reproducibly in pinned Linux containers:' \
	  '       make verify-reproducible' \
	  '  2. Offline Root Key ceremony (air-gapped host, never CI):' \
	  '       Issue SigningCertificate JSON (key_id, publisher, subkey_public_ed25519,' \
	  '       allowed_scopes, not_before, expires_at, root_signature_ed25519).' \
	  '  3. Embed signing_cert and bundle.digest_sha256 in the release manifest ($(SIGNING_MANIFEST))' \
	  '     and sign the canonical payload with the scoped Subkey ($(SUBKEY_SEED)) -> $(SIGNING_OUTPUT).' \
	  '  4. Verify manifest + artifact against the Root Key trust policy before publishing.' \
	  '  See SECURITY.md for full trust invariants and rotation rules.'
