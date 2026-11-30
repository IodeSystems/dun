package proto

// EditorOffer is what an ACP editor offered the session: its capabilities
// at initialize and the MCP servers of session/new or session/load. dun acp
// sends it as the control command "editor" with the action "offer <json>",
// at each session open and again after each snapshot (the engine may be a
// new one). It carries the servers' env and header values, which the engine
// needs to connect them; they are never shown, logged or saved.
type EditorOffer struct {
	// Client is the editor's clientInfo: "name version".
	Client string `json:"client,omitempty"`
	// Cwd is the session's cwd: the editor's workspace. Only paths in it go
	// through the editor's fs.
	Cwd string `json:"cwd"`
	// ReadText, WriteText, Terminal: clientCapabilities.fs.readTextFile,
	// .fs.writeTextFile and .terminal.
	ReadText  bool `json:"read_text,omitempty"`
	WriteText bool `json:"write_text,omitempty"`
	Terminal  bool `json:"terminal,omitempty"`
	// Other names the other capabilities offered ("elicitation.form",
	// "plan", "air:planFile").
	Other   []string       `json:"other,omitempty"`
	Servers []EditorServer `json:"servers,omitempty"`
}

// EditorServer is one MCP server of the editor's session/new mcpServers.
type EditorServer struct {
	Name string `json:"name"`
	// Transport: stdio, http, sse or acp.
	Transport string     `json:"transport"`
	Command   string     `json:"command,omitempty"`
	Args      []string   `json:"args,omitempty"`
	Env       []NamedVal `json:"env,omitempty"`
	URL       string     `json:"url,omitempty"`
	Headers   []NamedVal `json:"headers,omitempty"`
}

// NamedVal is an env variable or an HTTP header. Value is a secret as far
// as dun knows: only Name is shown.
type NamedVal struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}
