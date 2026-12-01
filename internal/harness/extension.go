package harness

import (
	"context"
	"fmt"
	"path/filepath"
	"sync"

	"github.com/iodesystems/agentkit/agent"
	"github.com/iodesystems/agentkit/mcpmgr"
	"github.com/iodesystems/dun/internal/mcpserver"
)

// A session's side of extensions (manifests: internal/mcpserver/extension.go):
// which are loaded, their hooks and index sinks, and surfacing their hits.

// Extensions is every loaded extension, bundled first.
func (h *Harness) Extensions() []mcpserver.Extension { return h.extensions() }

// ExtensionErrors are the manifests that did not load.
func (h *Harness) ExtensionErrors() []mcpserver.ExtError { return h.extErrs }

// extensions is the loaded list, or the bundled ones for a harness built
// without Start (tests).
func (h *Harness) extensions() []mcpserver.Extension {
	if h.exts != nil {
		return h.exts
	}
	return mcpserver.BundledExtensions()
}

// extension is the extension whose server is id.
func (h *Harness) extension(id string) (mcpserver.Extension, bool) {
	for _, e := range h.extensions() {
		if e.ID == id {
			return e, true
		}
	}
	return mcpserver.Extension{}, false
}

// hasTool reports whether tools has server id's tool name.
func hasTool(tools []mcpmgr.MCPTool, id, name string) bool {
	for _, t := range tools {
		if t.ServerID == id && t.Name == name {
			return true
		}
	}
	return false
}

// hookExt is the first extension taking hook whose server has tools in
// tools, i.e. is running.
func hookExt(exts []mcpserver.Extension, hook string, tools []mcpmgr.MCPTool) (mcpserver.Extension, bool) {
	for _, e := range exts {
		if !e.Subscribes(hook) {
			continue
		}
		for _, t := range tools {
			if t.ServerID == e.ID {
				return e, true
			}
		}
	}
	return mcpserver.Extension{}, false
}

// hookStarted reports whether an extension taking hook has its server up.
func (h *Harness) hookStarted(hook string) bool {
	if h.mgr == nil {
		return false
	}
	for _, e := range h.extensions() {
		if e.Subscribes(hook) && h.mgr.ServerStarted(e.ID) {
			return true
		}
	}
	return false
}

// indexSink is where e's index role sends documents, or nil.
//
// THE SEAM: dun sends documents in batches (500 paths a call) and forgets
// them again. raglit's MCP `ingest` takes one URL and it has no `forget`
// tool (asked of raglit, 2026-10-23), so its manifest names the CLI
// fallback ("cli": "raglit") and dun runs the server's own binary with the
// store flags of its serve args. Once the server's index tool takes a
// `paths` array and its forget tool exists, the MCP tools are used instead,
// with no change to dun or to the manifest: {"index", "paths"} to each.
func (h *Harness) indexSink(e mcpserver.Extension) *mcpDocsSink {
	r := e.Roles.Index
	if r == nil {
		return nil
	}
	h.srvMu.Lock()
	spec, ok := h.spec(e.ID)
	h.srvMu.Unlock()
	if !ok {
		return nil
	}
	if r.Tool != "" && h.mgr != nil && h.mgr.ServerStarted(e.ID) {
		tools := h.mgr.GetTools()
		if toolTakes(tools, e.ID, r.Tool, "paths") && hasTool(tools, e.ID, r.Forget) {
			return mcpIndexSink(h.mgr, e.ID, r.Tool, r.Forget)
		}
	}
	if r.CLI != "" && filepath.Base(spec.Command) == r.CLI {
		return raglitDocsSink(spec, h.raglitEnv())
	}
	return nil
}

// toolTakes reports whether server id's tool has the parameter param.
func toolTakes(tools []mcpmgr.MCPTool, id, tool, param string) bool {
	for _, t := range tools {
		if t.ServerID != id || t.Name != tool {
			continue
		}
		props, _ := t.InputSchema["properties"].(map[string]any)
		_, ok := props[param]
		return ok
	}
	return false
}

// mcpIndexSink sends documents through an extension's MCP tools, in the
// same batches the CLI gets.
func mcpIndexSink(mgr *mcpmgr.Manager, id, ingest, forget string) *mcpDocsSink {
	call := func(tool, index string, paths []string) error {
		for _, batch := range chunkArgs(paths, ingestBatch) {
			if _, err := mgr.CallTool(context.Background(), id, tool, map[string]any{"index": index, "paths": batch}); err != nil {
				return fmt.Errorf("%s %s: %w", id, tool, err)
			}
		}
		return nil
	}
	return &mcpDocsSink{
		ingest: func(index string, paths []string) error { return call(ingest, index, paths) },
		forget: func(index string, paths []string) error { return call(forget, index, paths) },
	}
}

// surfacer is the proactive search over the turn.before extensions: their
// finders, merged; which one each hit came from; and the reader of a short
// hit. One extension is that extension's finder as it is.
type surfacer struct {
	finder agent.DocFinder
	fetch  docBodyFunc
	from   func(docID string) string // the extension a hit came from
	idx    *hitIndexes               // the index each hit came from
	means  *indexMeaning             // which indexes search by meaning
	sel    map[string]string         // each extension's attached-index selector
}

// hitIndexes remembers the index each surfaced hit came from, and what
// raglit measured about it in the latest search (hitMeta): raglit tags every
// hit with both, and agent.DocHit has no field for them.
type hitIndexes struct {
	mu   sync.Mutex
	m    map[string]string
	meta map[string]hitMeta
}

// indexMeaning is which indexes search by meaning (have embeddings), read
// from each extension's list role (raglit's list_indexes, `meaning`). It is
// read once per surfacer — a new surfacer is built when a server restarts or
// the attach set changes (applyTools) — and once more for an index the list
// did not name. An index it does not know is left to docsPreparer.
type indexMeaning struct {
	mu    sync.Mutex
	known map[string]map[string]bool // extension → index → meaning
	asked map[string]bool            // extension, and extension+index after a miss
}

// indexedFinder is ragnotify's MCP finder that also records each hit's
// index and measures in idx, and reads which of those indexes search by
// meaning (list, the search role's list tool) into means.
type indexedFinder struct {
	mgr   *mcpmgr.Manager
	id    string
	tool  string
	list  string
	extra map[string]any
	idx   *hitIndexes
	means *indexMeaning
}

// multiFinder asks every finder and remembers which one answered each hit.
// Scores from two extensions do not compare, so each extension after the
// first is its own surfacing group (see group).
type multiFinder struct {
	ids     []string
	finders []agent.DocFinder
	mu      sync.Mutex
	from    map[string]string
}
