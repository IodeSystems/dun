# Static binaries the Harbor adapter uploads into each trial container.
# mcpshell: a release (MCPSHELL_VERSION=v0.17.0, built from the module
# proxy, so the binary is stamped with that version and not +dirty), else
# the checkout at MCPSHELL.
MCPSHELL ?= ../../../mcpshell
MCPSHELL_VERSION ?=
CA ?= /etc/ssl/certs/ca-certificates.crt

.PHONY: bin
bin:
	mkdir -p bin
	cd ../.. && CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o examples/harbor/bin/dun ./cmd/dun
ifneq ($(MCPSHELL_VERSION),)
	GOBIN=$(CURDIR)/bin GOWORK=off CGO_ENABLED=0 go install -trimpath -ldflags "-s -w" github.com/iodesystems/mcpshell/cmd/mcpshell@$(MCPSHELL_VERSION)
else
	cd $(MCPSHELL) && CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o $(CURDIR)/bin/mcpshell ./cmd/mcpshell
endif
	cp $(CA) bin/ca.crt
	cp commands.json bin/commands.json
