package protocol

import (
	"embed"
	"encoding/json"
	"fmt"
)

// The JSON Schemas of the wire (schema/*.json): envelope.json ($defs
// request, reply, error), errors.json (error data by code) and one file per
// method ($defs params, result). Clients in other languages read the same
// files.

//go:embed schema/*.json
var schemaFS embed.FS

// SchemaFile is schema/<name>.json: "envelope", "errors", or a method.
func SchemaFile(name string) ([]byte, error) {
	return schemaFS.ReadFile("schema/" + name + ".json")
}

// SchemaDef is one $defs entry of schema/<name>.json, with the file's other
// $defs beside it so its local $refs resolve.
func SchemaDef(name, def string) (map[string]any, error) {
	b, err := SchemaFile(name)
	if err != nil {
		return nil, err
	}
	var doc struct {
		Defs map[string]any `json:"$defs"`
	}
	if err := json.Unmarshal(b, &doc); err != nil {
		return nil, fmt.Errorf("schema %s: %w", name, err)
	}
	d, ok := doc.Defs[def].(map[string]any)
	if !ok {
		return nil, fmt.Errorf("schema %s: no $defs/%s", name, def)
	}
	out := map[string]any{"$defs": doc.Defs}
	for k, v := range d {
		out[k] = v
	}
	return out, nil
}
