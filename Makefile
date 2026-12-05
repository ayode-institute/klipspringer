# © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
# SPDX-License-Identifier: MIT
#
# Licensed under the MIT License. See LICENSE in the repository root.
# https://ayode.institute

.PHONY: build check test test-integration test-install
build:
	mkdir -p bin
	go build -trimpath -o bin/klipspringer ./cmd/klipspringer

check:
	test -z "$$(gofmt -l cmd internal plugin journal rawjson publication)"
	go vet ./...
	go test -count=1 ./internal/sourcecheck
	node --check plugin/server.mjs
	node tests/plugin.mjs
	bash -n install.sh
	bash -n tests/install-contract.sh

test:
	go test -count=1 ./...

test-integration: build
	test -n "$(SASSABY)" && test -n "$(BLESBOK)" && test -n "$(OPENCODE)"
	KLIP_FUSE_TEST=1 KLIP_BINARY="$(CURDIR)/bin/klipspringer" go test -race -count=1 -timeout=10m ./...

test-install:
	bash tests/install-contract.sh
