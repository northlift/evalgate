SHELL := /usr/bin/env bash
.DEFAULT_GOAL := help

ROOT := $(CURDIR)
LOCAL := $(ROOT)/.local
TOOLCHAIN := $(LOCAL)/toolchain
BIN := $(LOCAL)/bin
DIST := $(ROOT)/dist

VERSION ?= 0.1.8
MANAGER_IMAGE ?= evalgate-manager:local
WORKER_IMAGE ?= evalgate-worker:local
GO ?= $(shell command -v go 2>/dev/null || echo $(TOOLCHAIN)/go/bin/go)
CONTROLLER_GEN ?= $(shell command -v controller-gen 2>/dev/null || echo $(BIN)/controller-gen)
PYTHON ?= $(shell test -x $(LOCAL)/venv/bin/python && echo $(LOCAL)/venv/bin/python || command -v python3)
PYTEST ?= $(shell test -x $(LOCAL)/venv/bin/pytest && echo $(LOCAL)/venv/bin/pytest || command -v pytest)
GOFMT ?= $(shell command -v gofmt 2>/dev/null || echo $(TOOLCHAIN)/go/bin/gofmt)
TOFU ?= $(shell command -v tofu 2>/dev/null || command -v terraform 2>/dev/null || echo tofu)
DOCKER := ./scripts/env-exec.sh docker

.PHONY: help fmt fmt-check vet boundary-check terraform-check lint test test-go test-python manifests manifests-check helm-lint build manager-image worker-image kind-up kind-down e2e package-release verify-release ci clean

help:
	@echo "Targets:"
	@echo "  fmt              Format Go sources and generated API code"
	@echo "  fmt-check        Fail if Go sources are not gofmt-clean"
	@echo "  vet              Run go vet"
	@echo "  boundary-check   Scan public files for private identifiers or credentials"
	@echo "  terraform-check  Format-check, initialize and validate infra/terraform"
	@echo "  test-go          Run Go unit tests"
	@echo "  test-python      Run Python worker unit tests"
	@echo "  test             Run all unit tests"
	@echo "  manifests        Regenerate DeepCopy code and CRDs, sync chart CRDs"
	@echo "  manifests-check  Fail if generated manifests are not up to date"
	@echo "  helm-lint        Lint and render the Helm chart"
	@echo "  build            Build static manager and gate binaries in dist/bin"
	@echo "  manager-image    Build local manager container image"
	@echo "  worker-image     Build local worker container image"
	@echo "  kind-up          Create local disposable Kind cluster"
	@echo "  kind-down        Remove only the owned disposable Kind cluster"
	@echo "  e2e              Run full Kind/Helm end-to-end suite"
	@echo "  package-release  Package checksummed release assets (requires E2E_SUMMARY)"
	@echo "  verify-release   Verify a release bundle on a fresh Kind cluster (RELEASE_DIR=...)"
	@echo "  ci               Local CI-equivalent checks (no cluster required)"
	@echo "  clean            Remove disposable Kind cluster and local build outputs"

fmt:
	$(GO) fmt ./...

fmt-check:
	@unformatted="$$($(GOFMT) -l api cmd internal)"; if [ -n "$$unformatted" ]; then echo "gofmt required:"; echo "$$unformatted"; exit 1; fi

vet:
	$(GO) vet ./...

boundary-check:
	./scripts/check-boundaries.sh

terraform-check:
	cd infra/terraform && $(TOFU) fmt -check -recursive && $(TOFU) init -backend=false -input=false -lockfile=readonly -no-color >/dev/null && $(TOFU) validate -no-color

lint: fmt-check vet boundary-check

test-go:
	$(GO) test ./...

test-python:
	cd worker && $(PYTEST) -q

test: test-go test-python

manifests:
	$(CONTROLLER_GEN) object paths=./api/...
	$(CONTROLLER_GEN) crd:crdVersions=v1,allowDangerousTypes=true paths=./api/... output:crd:dir=config/crd/bases
	mkdir -p charts/evalgate/crds
	cp config/crd/bases/evalgate.northlift.dev_agentevaluations.yaml charts/evalgate/crds/evalgate.northlift.dev_agentevaluations.yaml

manifests-check: manifests
	@git diff --exit-code -- api/v1alpha1/zz_generated.deepcopy.go config/crd/bases charts/evalgate/crds || (echo "generated manifests are stale; run make manifests" >&2; exit 1)

helm-lint:
	helm lint charts/evalgate
	helm template evalgate charts/evalgate --namespace evalgate-system > /dev/null

build:
	mkdir -p dist/bin
	CGO_ENABLED=0 $(GO) build -trimpath -ldflags "-s -w -X main.version=$(VERSION)" -o dist/bin/manager ./cmd/manager
	CGO_ENABLED=0 $(GO) build -trimpath -ldflags "-s -w" -o dist/bin/gate ./cmd/gate

manager-image: build
	$(DOCKER) build --build-arg VERSION=$(VERSION) -f Dockerfile.manager -t $(MANAGER_IMAGE) .

worker-image:
	$(DOCKER) build --build-arg VERSION=$(VERSION) -f Dockerfile -t $(WORKER_IMAGE) .

kind-up:
	./scripts/kind-up.sh

kind-down:
	./scripts/kind-down.sh

e2e:
	MANAGER_IMAGE=$(MANAGER_IMAGE) WORKER_IMAGE=$(WORKER_IMAGE) ./scripts/e2e.sh

package-release: build manager-image worker-image
	VERSION=$(VERSION) ./scripts/package-release.sh

verify-release:
	./scripts/verify-release.sh

ci: lint test helm-lint manifests-check terraform-check

clean:
	./scripts/kind-down.sh
	rm -rf dist
