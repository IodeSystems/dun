package protocol

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"unicode/utf16"
)

// The tools hash (docs/mcpx-protocol.md "Tools hash"). A tool's hash is
// the SHA-256, lowercase hex, of the canonical JSON of
//
//	{"description": <string>, "inputSchema": <value>, "name": <string>, "outputSchema": <value>}
//
// with every key present: description "" when the server sent none, a
// schema null when the server sent none. A server's tools hash is the
// SHA-256 of the canonical JSON of the array of those objects, sorted by
// name. Canonical JSON is RFC 8785 (JCS).

// HashInput is the four fields a tool's hash covers. A schema is the
// server's JSON; empty is null.
type HashInput struct {
	Name, Description         string
	InputSchema, OutputSchema json.RawMessage
}

// Input is t's hash input.
func (t Tool) Input() HashInput {
	return HashInput{Name: t.Name, Description: t.Description, InputSchema: t.InputSchema, OutputSchema: t.OutputSchema}
}

func (h HashInput) canonical() ([]byte, error) {
	obj := map[string]any{"name": h.Name, "description": h.Description}
	for k, raw := range map[string]json.RawMessage{"inputSchema": h.InputSchema, "outputSchema": h.OutputSchema} {
		var v any
		if len(bytes.TrimSpace(raw)) > 0 {
			if err := json.Unmarshal(raw, &v); err != nil {
				return nil, fmt.Errorf("tool %q: %s: %w", h.Name, k, err)
			}
		}
		obj[k] = v
	}
	return Canonical(obj)
}

// ToolHash is the hash of one tool.
func ToolHash(h HashInput) (string, error) {
	b, err := h.canonical()
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:]), nil
}

// ToolsHash is the hash of a server's tool list, in any order.
func ToolsHash(tools []HashInput) (string, error) {
	type item struct {
		name string
		b    []byte
	}
	items := make([]item, 0, len(tools))
	for _, t := range tools {
		b, err := t.canonical()
		if err != nil {
			return "", err
		}
		items = append(items, item{t.Name, b})
	}
	slices.SortStableFunc(items, func(a, b item) int {
		if c := compareUTF16(a.name, b.name); c != 0 {
			return c
		}
		return bytes.Compare(a.b, b.b) // duplicate names: still one order
	})
	var buf bytes.Buffer
	buf.WriteByte('[')
	for i, it := range items {
		if i > 0 {
			buf.WriteByte(',')
		}
		buf.Write(it.b)
	}
	buf.WriteByte(']')
	sum := sha256.Sum256(buf.Bytes())
	return hex.EncodeToString(sum[:]), nil
}

// CanonicalJSON is data (one JSON value) in canonical form.
func CanonicalJSON(data []byte) ([]byte, error) {
	var v any
	d := json.NewDecoder(bytes.NewReader(data))
	if err := d.Decode(&v); err != nil {
		return nil, err
	}
	if d.More() {
		return nil, fmt.Errorf("canonical json: more than one value")
	}
	return Canonical(v)
}

// Canonical is v, a value as encoding/json decodes into any (nil, bool,
// float64, json.Number, string, []any, map[string]any), in RFC 8785 form:
// no whitespace; object keys sorted by their UTF-16 code units; strings
// with only ", \ and the control characters escaped (\b \f \n \r \t, else
// \u00xx); numbers as ECMAScript writes an IEEE-754 double.
func Canonical(v any) ([]byte, error) {
	var buf bytes.Buffer
	if err := writeCanonical(&buf, v); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func writeCanonical(buf *bytes.Buffer, v any) error {
	switch x := v.(type) {
	case nil:
		buf.WriteString("null")
	case bool:
		if x {
			buf.WriteString("true")
		} else {
			buf.WriteString("false")
		}
	case float64:
		return writeNumber(buf, x)
	case json.Number:
		f, err := x.Float64()
		if err != nil {
			return fmt.Errorf("canonical json: number %s: %w", x, err)
		}
		return writeNumber(buf, f)
	case string:
		writeString(buf, x)
	case []any:
		buf.WriteByte('[')
		for i, e := range x {
			if i > 0 {
				buf.WriteByte(',')
			}
			if err := writeCanonical(buf, e); err != nil {
				return err
			}
		}
		buf.WriteByte(']')
	case map[string]any:
		keys := make([]string, 0, len(x))
		for k := range x {
			keys = append(keys, k)
		}
		slices.SortFunc(keys, compareUTF16)
		buf.WriteByte('{')
		for i, k := range keys {
			if i > 0 {
				buf.WriteByte(',')
			}
			writeString(buf, k)
			buf.WriteByte(':')
			if err := writeCanonical(buf, x[k]); err != nil {
				return err
			}
		}
		buf.WriteByte('}')
	default:
		return fmt.Errorf("canonical json: %T is not a JSON value", v)
	}
	return nil
}

// writeNumber writes f as ECMAScript's Number.prototype.toString does, which
// encoding/json's float64 encoding follows (plain for 1e-6 <= |f| < 1e21,
// else exponent form with no leading zero in the exponent); -0 is 0.
func writeNumber(buf *bytes.Buffer, f float64) error {
	if math.IsNaN(f) || math.IsInf(f, 0) {
		return fmt.Errorf("canonical json: %v is not a JSON number", f)
	}
	if f == 0 {
		buf.WriteByte('0')
		return nil
	}
	b, err := json.Marshal(f)
	if err != nil {
		return err
	}
	buf.Write(b)
	return nil
}

const hexDigits = "0123456789abcdef"

func writeString(buf *bytes.Buffer, s string) {
	buf.WriteByte('"')
	for _, r := range s { // invalid UTF-8 reads as U+FFFD, as the decoder does
		switch r {
		case '"':
			buf.WriteString(`\"`)
		case '\\':
			buf.WriteString(`\\`)
		case '\b':
			buf.WriteString(`\b`)
		case '\f':
			buf.WriteString(`\f`)
		case '\n':
			buf.WriteString(`\n`)
		case '\r':
			buf.WriteString(`\r`)
		case '\t':
			buf.WriteString(`\t`)
		default:
			if r < 0x20 {
				buf.WriteString(`\u00`)
				buf.WriteByte(hexDigits[r>>4])
				buf.WriteByte(hexDigits[r&0xf])
			} else {
				buf.WriteRune(r)
			}
		}
	}
	buf.WriteByte('"')
}

// compareUTF16 orders a and b by their UTF-16 code units (RFC 8785 §3.2.3).
// It differs from byte order only where a code point above U+FFFF meets one
// in U+E000..U+FFFF.
func compareUTF16(a, b string) int {
	return slices.Compare(utf16.Encode([]rune(a)), utf16.Encode([]rune(b)))
}
