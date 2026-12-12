#!/usr/bin/env bash
# The packages `make test-pinned` tests: those whose tests can reach the
# tools release/deps.json pins (poly-lsp-mcp, raglit). A test reaches one
# only through dun's own code that names, resolves or runs them:
# internal/mcpserver (ResolveTool, FindCommand, EnsureCommand: the
# $DUN_POLY_LSP_MCP and $DUN_RAGLIT overrides, the pinned copies), and
# internal/depver and internal/procps (their versions, their processes).
# So: every package whose tests import one of those, directly or not,
# computed from `go list` each run, so a new package that reaches them is
# in without a list to keep.
#
# Measured 2026-12-11 (test-times.md): with logging wrappers as both
# overrides and on PATH, a full `go test ./...` ran raglit from cmd/dun's
# and internal/harness's tests only, and poly-lsp-mcp from none; every
# package that ran one is in this set. The other packages never see the
# pins, so their results under them are make test's.
#
# Prints import paths, one line, space-separated.
set -euo pipefail
cd "$(dirname "$0")/.."
mod=$(go list -m)
go list -test -f '{{.ImportPath}} {{join .Deps " "}}' ./... |
	awk -v a="$mod/internal/mcpserver" -v b="$mod/internal/depver" -v c="$mod/internal/procps" '
	{
		p = $1; sub(/ .*/, "", p)
		hit = (p == a || p == b || p == c)
		for (i = 2; i <= NF && !hit; i++) if ($i == a || $i == b || $i == c) hit = 1
		if (hit) print p
	}' |
	sed -E 's/\.test$//; s/_test$//' | sort -u | tr '\n' ' '
echo
