# Static binaries the Harbor adapter uploads into each trial container.
# This tree's dun runs no mcpshell: mcpx (dunctl mcp, and the Python and JS
# runtimes dun links into each session's PYTHONPATH and NODE_PATH) is built
# into dun, so dun and ca.crt are all a trial needs. A baseline arm whose bin dir holds an
# older dun that does: MCPSHELL_VERSION=v0.17.0 adds that release (built from
# the module proxy, so the binary is stamped with that version and not
# +dirty), and commands.json, its declared commands.
MCPSHELL_VERSION ?=
CA ?= /etc/ssl/certs/ca-certificates.crt

.PHONY: bin
bin:
	mkdir -p bin
	cd ../.. && CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o examples/harbor/bin/dun ./cmd/dun
ifneq ($(MCPSHELL_VERSION),)
	GOBIN=$(CURDIR)/bin GOWORK=off CGO_ENABLED=0 go install -trimpath -ldflags "-s -w" github.com/iodesystems/mcpshell/cmd/mcpshell@$(MCPSHELL_VERSION)
	cp commands.json bin/commands.json
endif
	cp $(CA) bin/ca.crt
