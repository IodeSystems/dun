package frontmatter

import "testing"

func TestSplitFrontmatter_TheShapesSkillFilesUse(t *testing.T) {
	meta, body := Split("---\nname: pdf\ndescription: \"Read \\\"PDFs\\\": forms, text.\"\nlicense: x\nmetadata:\n  nested: y\n---\n# Body\n")
	if meta["name"] != "pdf" || meta["description"] != `Read "PDFs": forms, text.` || body != "# Body\n" {
		t.Errorf("quoted: %q %q", meta, body)
	}
	if _, ok := meta["nested"]; ok {
		t.Error("a nested key is not top-level")
	}
	meta, _ = Split("---\nname: a\ndescription: >\n  folded over\n  two lines\nother: 'it''s'\n---\n")
	if meta["description"] != "folded over two lines" || meta["other"] != "it's" {
		t.Errorf("folded/single-quoted: %q", meta)
	}
	if meta, body := Split("no frontmatter"); len(meta) != 0 || body != "no frontmatter" {
		t.Error("plain text")
	}
}

// A description wrapped onto the lines below its key, quoted (a plugin's
// math-olympiad skill) or plain, is read whole; a nested map is not a value.
func TestSplitFrontmatter_WrappedValues(t *testing.T) {
	meta, _ := Split("---\nname: m\ndescription:\n  \"Solve it, with 'quotes'\n  over lines.\"\nmetadata:\n  k: v\nplain: one\n  two\nkeep: |2-\n  kept\n---\n")
	if meta["description"] != "Solve it, with 'quotes' over lines." {
		t.Errorf("quoted wrap: %q", meta["description"])
	}
	if meta["metadata"] != "" || meta["k"] != "" {
		t.Errorf("nested: %q", meta)
	}
	if meta["plain"] != "one two" || meta["keep"] != "kept" {
		t.Errorf("plain wrap, block indicator: %q", meta)
	}
}
