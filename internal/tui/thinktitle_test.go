package tui

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"testing"
)

// thinkCase is one case of a thought's folded line: want is
// thinkHeadline(text, live), the title (thinkTitle) else the first line.
// The shape the desk's port reads (desk/src/tools/think.test.ts), so the
// terminal and the desk run one table.
type thinkCase struct {
	Name string `json:"name"`
	Text string `json:"text"`
	Live bool   `json:"live"`
	Want string `json:"want"`
}

// TestThinkHeadline runs testdata/thinktitle.json (the TUI's cases) and the
// desk's desk/src/tools/thinktitle.json when it is in the tree.
func TestThinkHeadline(t *testing.T) {
	for _, f := range []struct {
		path     string
		optional bool
	}{{"testdata/thinktitle.json", false}, {"../../desk/src/tools/thinktitle.json", true}} {
		b, err := os.ReadFile(f.path)
		if errors.Is(err, fs.ErrNotExist) && f.optional {
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		var cases []thinkCase
		if err := json.Unmarshal(b, &cases); err != nil {
			t.Fatalf("%s: %v", f.path, err)
		}
		if len(cases) == 0 {
			t.Fatalf("%s: no cases", f.path)
		}
		for _, c := range cases {
			t.Run(f.path+"/"+c.Name, func(t *testing.T) {
				if got := thinkHeadline(c.Text, c.Live); got != c.Want {
					t.Errorf("thinkHeadline(%q, %v) = %q, want %q", c.Text, c.Live, got, c.Want)
				}
			})
		}
	}
}
