package protocol

import (
	"bytes"
	"encoding/json"
	"maps"
	"slices"
)

// Server states (Server.State).
const (
	StateRunning  = "running"  // connected; its tools are known
	StateStarting = "starting" // a start is in flight
	StateStopped  = "stopped"  // on, not running: the next mcp.tools or mcp.call starts it
	StateOff      = "off"      // switched off for this caller
	StateFailed   = "failed"   // the last start failed (Server.Error says why)
	StateMissing  = "missing"  // its command is not installed
)

// Auth states (Auth.State).
const (
	AuthNone         = "none"          // the server takes no credentials (stdio, or no auth)
	AuthOK           = "ok"            // a credential is in hand (logged in, a bearer, a token command)
	AuthNeedsLogin   = "needs_login"   // the person must log in: a call fails with needs_login
	AuthLoginPending = "login_pending" // a login was started and has not ended
)

// Binding languages (BindingsParams.Lang).
const (
	LangPython = "python"
	LangTS     = "ts"
)

// ServersParams are mcp.servers's params.
type ServersParams struct {
	// Workspace is the caller's directory, for the project layer of the
	// server config. The dund socket only; a session socket ignores it.
	Workspace string `json:"workspace,omitempty"`
}

// ServersResult is mcp.servers's result: every server the caller may use,
// on or off, in id order.
type ServersResult struct {
	Servers []Server `json:"servers"`
}

// Server is one server's state. It never holds a header, an env value, an
// argument or a token.
type Server struct {
	ID    string `json:"id"`
	State string `json:"state"`
	Auth  Auth   `json:"auth"`
	// Tools is how many tools are on for the caller (0 when not running).
	Tools int `json:"tools"`
	// ToolsHash is the tools hash (ToolsHash) when the server is running.
	ToolsHash string `json:"tools_hash,omitempty"`
	// Error is why the last start failed (failed, missing).
	Error string `json:"error,omitempty"`
	// Description is a few words on what the server is for, at most 60
	// characters, one line: the person's (mcp.json), else what the server
	// says of itself. For a listing; clients decide nothing on it.
	Description string `json:"description,omitempty"`
}

// Auth is a server's credential state. Detail is for a reader ("oauth:
// logged in as carl until Nov 28 09:00"); clients decide on State.
type Auth struct {
	State  string `json:"state"`
	Detail string `json:"detail,omitempty"`
}

// ToolsParams are mcp.tools's params.
type ToolsParams struct {
	Server    string `json:"server"`
	Workspace string `json:"workspace,omitempty"`
}

// ToolsResult is mcp.tools's result.
type ToolsResult struct {
	Server    string `json:"server"`
	ToolsHash string `json:"tools_hash"`
	// Tools are the tools on for the caller, in name order.
	Tools []Tool `json:"tools"`
	// Off names the tools switched off for the caller.
	Off []string `json:"off,omitempty"`
}

// Tool is one tool as the MCP server listed it. InputSchema and
// OutputSchema are the server's JSON, byte for byte.
type Tool struct {
	Name         string          `json:"name"`
	Title        string          `json:"title,omitempty"`
	Description  string          `json:"description"`
	InputSchema  json.RawMessage `json:"input_schema"`
	OutputSchema json.RawMessage `json:"output_schema,omitempty"`
	// Annotations are the server's hints (readOnlyHint, …), as sent.
	Annotations json.RawMessage `json:"annotations,omitempty"`
	// Hash is the tool hash (ToolHash).
	Hash string `json:"hash"`
}

// BindingsParams are mcp.bindings's params.
type BindingsParams struct {
	Server    string `json:"server"`
	Lang      string `json:"lang"`
	Workspace string `json:"workspace,omitempty"`
}

// BindingsResult is mcp.bindings's result: where the generated module is.
type BindingsResult struct {
	Server    string `json:"server"`
	Lang      string `json:"lang"`
	ToolsHash string `json:"tools_hash"`
	// Path is the module's file, readable from the caller's filesystem (in
	// a session: under <isoTmp>/lib, which is on PYTHONPATH / NODE_PATH).
	Path string `json:"path"`
	// Import is what a program writes to load it: "dun_mcp.servers.github",
	// "@iodesystems/dun-mcp/servers/github".
	Import string `json:"import"`
	// Generator is the generator's version, as in the module's header.
	Generator string `json:"generator"`
}

// CallParams are mcp.call's params.
type CallParams struct {
	Server string `json:"server"`
	Tool   string `json:"tool"`
	// Args is a JSON object (absent: {}).
	Args json.RawMessage `json:"args,omitempty"`
	// Hash is the tool hash the client's binding was made from. Absent: no
	// stale check.
	Hash string `json:"hash,omitempty"`
	// OutDir is an absolute directory, visible to server and client, that
	// binary content and long text are written into. Absent: all inline.
	OutDir string `json:"out_dir,omitempty"`
	// InlineMax is the longest text block kept inline when OutDir is set,
	// in bytes (0: DefaultInlineMax).
	InlineMax int    `json:"inline_max,omitempty"`
	Workspace string `json:"workspace,omitempty"`
}

// CallResult is mcp.call's result: MCP's CallToolResult, with files.
type CallResult struct {
	Content []Block `json:"content"`
	// Structured is the tool's structuredContent, as sent.
	Structured json.RawMessage `json:"structured,omitempty"`
	IsError    bool            `json:"is_error"`
	// Files are the files written into out_dir, in content order.
	Files []File `json:"files,omitempty"`
	// Stale: params.hash was not the tool's hash; the args matched the
	// current schema and the call ran.
	Stale bool `json:"stale,omitempty"`
	// Hash is the tool's current hash.
	Hash string `json:"hash"`
}

// File is one file written into out_dir.
type File struct {
	Path  string `json:"path"`
	Mime  string `json:"mime"`
	Bytes int64  `json:"bytes"`
}

// Limits and defaults.
const (
	MaxRequest       = 1 << 20   // a request line, args included
	MaxReply         = 128 << 20 // a reply line
	DefaultInlineMax = 256 << 10 // text kept inline when out_dir is set
	// One call's spill into out_dir, at most: files and decoded bytes
	// (over either: too_large).
	DefaultSpillFiles = 256
	DefaultSpillBytes = 256 << 20
)

// Block is one MCP content block. The fields MCP defines for text, image,
// audio, resource and resource_link are typed; any other field, and every
// field of a block type this package does not know, is kept in Extra and
// written back as it came. Path is mcpx's: the file a spilled block's data
// went to (Data or Resource.Blob is then empty).
type Block struct {
	Type     string                     `json:"type"`
	Text     string                     `json:"text,omitempty"`
	Data     string                     `json:"data,omitempty"`
	MimeType string                     `json:"mimeType,omitempty"`
	URI      string                     `json:"uri,omitempty"`
	Name     string                     `json:"name,omitempty"`
	Resource *Resource                  `json:"resource,omitempty"`
	Path     string                     `json:"path,omitempty"`
	Extra    map[string]json.RawMessage `json:"-"`
}

// Resource is an embedded resource (a resource block's "resource").
type Resource struct {
	URI      string `json:"uri"`
	MimeType string `json:"mimeType,omitempty"`
	Text     string `json:"text,omitempty"`
	Blob     string `json:"blob,omitempty"`
	Path     string `json:"path,omitempty"`
}

var blockKeys = []string{"type", "text", "data", "mimeType", "uri", "name", "resource", "path"}

type blockFields Block // no methods: the default (un)marshal

// UnmarshalJSON reads the typed fields and keeps the rest in Extra.
func (b *Block) UnmarshalJSON(data []byte) error {
	var f blockFields
	if err := json.Unmarshal(data, &f); err != nil {
		return err
	}
	var all map[string]json.RawMessage
	if err := json.Unmarshal(data, &all); err != nil {
		return err
	}
	for _, k := range blockKeys {
		delete(all, k)
	}
	*b = Block(f)
	if len(all) > 0 {
		b.Extra = all
	}
	return nil
}

// MarshalJSON writes the typed fields, then Extra's (a typed field wins).
// Text is not HTML-escaped (a tool's "<" stays "<"): json.Encoder's
// SetEscapeHTML(false) does not reach inside a Marshaler.
func (b Block) MarshalJSON() ([]byte, error) {
	var tb bytes.Buffer
	enc := json.NewEncoder(&tb)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(blockFields(b)); err != nil {
		return nil, err
	}
	typed := bytes.TrimRight(tb.Bytes(), "\n")
	if len(b.Extra) == 0 {
		return typed, nil
	}
	var buf bytes.Buffer
	buf.Write(typed[:len(typed)-1])
	for _, k := range slices.Sorted(maps.Keys(b.Extra)) {
		if slices.Contains(blockKeys, k) {
			continue
		}
		kb, _ := json.Marshal(k)
		buf.WriteByte(',')
		buf.Write(kb)
		buf.WriteByte(':')
		buf.Write(b.Extra[k])
	}
	buf.WriteByte('}')
	return buf.Bytes(), nil
}

// LoginData is an error's data for needs_login.
type LoginData struct {
	Server string `json:"server"`
	// Login is the command the person runs: "dun mcp login github".
	Login string `json:"login"`
}

// ArgsData is an error's data for invalid_args and stale.
type ArgsData struct {
	// Hash is the tool's current hash (stale).
	Hash   string     `json:"hash,omitempty"`
	Errors []ArgError `json:"errors"`
}

// ArgError is one place args do not match the schema. Path is a JSON
// Pointer into args ("" the whole object, "/repo/owner").
type ArgError struct {
	Path    string `json:"path"`
	Message string `json:"message"`
}

// NotFoundData is an error's data for unknown_server, unknown_tool and
// tool_off.
type NotFoundData struct {
	Server string `json:"server"`
	Tool   string `json:"tool,omitempty"`
	// Known are the ids (or tool names) the caller may use, for a hint.
	Known []string `json:"known,omitempty"`
}

// Scope ops (ScopeParams.Op).
const (
	ScopeAdd     = "add"
	ScopeRemove  = "remove"
	ScopeEnable  = "enable"
	ScopeDisable = "disable"
)

// ScopeParams are mcp.scope's params: one edit of the session's own
// servers. Spec is the server's definition for add, as an entry of
// mcp.json ({"id", "command", "args", "url", "env", …}); its id is Server.
type ScopeParams struct {
	Op     string          `json:"op"`
	Server string          `json:"server"`
	Spec   json.RawMessage `json:"spec,omitempty"`
}

// ScopeResult is mcp.scope's result: what was done, for a reader, and the
// file written ("" for a session with no file).
type ScopeResult struct {
	Message string `json:"message"`
	Path    string `json:"path,omitempty"`
}
