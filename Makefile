# `make help` lists every target. Lint, build, test, and release come from the
# central go-makefile pipeline that bootstrap.mk fetches at parse time. Do NOT
# add project-local lint, deadcode, audit, fmt, vet, or staticcheck targets.

BINARY := terraform-provider-smtp2go
CMD    := .

GO_MK_MODULES := go-build.mk go-release.mk

include bootstrap.mk

.DEFAULT_GOAL := build

PROVIDER_VERSION   := 0.1.0
PROVIDER_HOST      := registry.tf.infra.goodkind.io
PROVIDER_NAMESPACE := goodkind
PROVIDER_ADDRESS   := $(PROVIDER_HOST)/$(PROVIDER_NAMESPACE)/smtp2go
MIRROR_DIRECTORY   := $(HOME)/.terraform.d/plugins/$(PROVIDER_ADDRESS)/$(PROVIDER_VERSION)/$(shell go env GOOS)_$(shell go env GOARCH)

.PHONY: install-mirror

# OpenTofu reads this directory as an implied local mirror.
install-mirror:
	mkdir -p "$(MIRROR_DIRECTORY)"
	go build -ldflags "-X main.version=$(PROVIDER_VERSION)" \
		-o "$(MIRROR_DIRECTORY)/$(BINARY)_v$(PROVIDER_VERSION)" .
