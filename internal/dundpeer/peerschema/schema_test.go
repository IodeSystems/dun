package peerschema

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path"
	"reflect"
	"strings"
	"testing"

	"github.com/iodesystems/dun/internal/dundpeer"
	_ "github.com/iodesystems/dun/internal/hostshare" // share.list, share.http
)

const schemaFile = "schema.txt"

// The registry is the committed schema.txt.
func TestSchemaCommitted(t *testing.T) {
	got := render(dundpeer.Types())
	if os.Getenv("DUN_UPDATE_GOLDEN") == "1" {
		if err := os.WriteFile(schemaFile, got, 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(schemaFile)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(want, got) {
		t.Fatalf("internal/dundpeer/peerschema/%s is not the registry. A peer type changed: check that the change keeps the wire (an old dund sends and reads it), then regenerate it:\n"+
			"  DUN_UPDATE_GOLDEN=1 go test ./internal/dundpeer/peerschema/\n"+
			"the registry's:\n%s", schemaFile, got)
	}
}

// render is the registry as text: each type, then each struct it reaches.
func render(types []dundpeer.Type) []byte {
	var b strings.Builder
	r := &renderer{seen: map[reflect.Type]bool{}}
	b.WriteString("# dundpeer's peer types (internal/dundpeer/registry.go).\n")
	b.WriteString("# Regenerate: DUN_UPDATE_GOLDEN=1 go test ./internal/dundpeer/peerschema/\n")
	for _, t := range types {
		b.WriteString("\n")
		if t.Stream {
			fmt.Fprintf(&b, "%s: stream\n", t.Name)
			fmt.Fprintf(&b, "  head: %s\n", r.name(t.In))
			for _, m := range t.Msgs {
				what := "nothing"
				if m.Type != nil {
					what = r.name(m.Type)
				}
				fmt.Fprintf(&b, "  message %q: %s\n", m.Name, what)
			}
			continue
		}
		fmt.Fprintf(&b, "%s: request, class %s, %s\n", t.Name, t.Class, t.Resend)
		fmt.Fprintf(&b, "  body: %s\n", r.name(t.In))
		fmt.Fprintf(&b, "  reply: %s\n", r.name(t.Out))
	}
	for i := 0; i < len(r.structs); i++ { // r.fields appends as it finds more
		s := r.structs[i]
		fmt.Fprintf(&b, "\nstruct %s\n", r.name(s))
		for _, f := range r.fields(s) {
			b.WriteString("  " + f + "\n")
		}
	}
	return []byte(b.String())
}

type renderer struct {
	seen    map[reflect.Type]bool
	structs []reflect.Type // named structs, in the order found
}

var (
	rawMessage = reflect.TypeFor[json.RawMessage]()
	marshaler  = reflect.TypeFor[json.Marshaler]()
)

// name is how a field's or a body's type is written: a named struct by its
// package and name (rendered below), anything else spelled out.
func (r *renderer) name(t reflect.Type) string {
	switch {
	case t == rawMessage:
		return "json.RawMessage (any JSON)"
	case t.Kind() != reflect.Struct && t.Kind() != reflect.Interface && t.Implements(marshaler):
		return qualified(t) + " (marshals itself)"
	}
	switch t.Kind() {
	case reflect.Pointer:
		return "*" + r.name(t.Elem())
	case reflect.Slice:
		if t.Elem().Kind() == reflect.Uint8 {
			return "[]byte (base64)"
		}
		return "[]" + r.name(t.Elem())
	case reflect.Array:
		return fmt.Sprintf("[%d]%s", t.Len(), r.name(t.Elem()))
	case reflect.Map:
		return "map[" + r.name(t.Key()) + "]" + r.name(t.Elem())
	case reflect.Interface:
		return "any"
	case reflect.Struct:
		if t.Name() == "" {
			return "{" + strings.Join(r.fields(t), "; ") + "}"
		}
		if !r.seen[t] {
			r.seen[t] = true
			r.structs = append(r.structs, t)
		}
		return qualified(t)
	}
	if t.Name() != t.Kind().String() { // a named basic type
		return qualified(t) + " (" + t.Kind().String() + ")"
	}
	return t.Kind().String()
}

func qualified(t reflect.Type) string {
	if t.PkgPath() == "" {
		return t.Name()
	}
	return path.Base(t.PkgPath()) + "." + t.Name()
}

// fields is a struct's JSON fields as encoding/json writes them: each
// name, its type and its options; an embedded struct with no name of its
// own puts its fields in its parent's.
func (r *renderer) fields(t reflect.Type) []string {
	var out []string
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		tag := f.Tag.Get("json")
		if tag == "-" {
			continue
		}
		name, opts, _ := strings.Cut(tag, ",")
		ft := f.Type
		if f.Anonymous && name == "" {
			et := ft
			if et.Kind() == reflect.Pointer {
				et = et.Elem()
			}
			if et.Kind() == reflect.Struct {
				out = append(out, r.fields(et)...)
				continue
			}
		}
		if !f.IsExported() {
			continue
		}
		if name == "" {
			name = f.Name
		}
		s := name + " " + r.name(ft)
		if opts != "" {
			s += " (" + opts + ")"
		}
		out = append(out, s)
	}
	return out
}
