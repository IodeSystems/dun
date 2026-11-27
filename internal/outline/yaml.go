package outline

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"strings"

	"go.yaml.in/yaml/v3"
)

// parseYAML: go.yaml.in/yaml/v3's node tree, ids $.a.b[2]; several
// documents are $[0], $[1], …. A node runs from its key's line (an item's
// first line) to the line before its next sibling, blank and comment lines
// at its end left out. A flow collection ({a: 1}) is one node.
func parseYAML(t *Tree, ls *lines) error {
	t.data = true
	dec := yaml.NewDecoder(bytes.NewReader(ls.src))
	var docs []*yaml.Node
	for {
		var d yaml.Node
		err := dec.Decode(&d)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return err
		}
		if len(d.Content) > 0 {
			docs = append(docs, d.Content[0])
		}
	}
	end := trimYAML(ls, 1, ls.n())
	switch len(docs) {
	case 0:
		return nil
	case 1:
		t.Root.Kind = yamlKind(docs[0])
		t.Root.Children = yamlChildren(ls, docs[0], end)
		return nil
	}
	for i, d := range docs {
		e := end
		if i+1 < len(docs) {
			e = yamlStart(docs[i+1]) - 1
		}
		e = trimYAML(ls, yamlStart(d), e)
		n := &Node{Kind: "document", Seg: fmt.Sprintf("[%d]", i), Start: yamlStart(d), End: e}
		n.Children = yamlChildren(ls, d, e)
		t.Root.Children = append(t.Root.Children, n)
	}
	t.Note = fmt.Sprintf("%d documents", len(docs))
	return nil
}

func yamlStart(n *yaml.Node) int {
	if n.Kind == yaml.MappingNode && len(n.Content) > 0 && n.Style&yaml.FlowStyle == 0 {
		return n.Content[0].Line
	}
	return n.Line
}

func yamlKind(n *yaml.Node) string {
	switch n.Kind {
	case yaml.MappingNode:
		return "map"
	case yaml.SequenceNode:
		return "list"
	case yaml.AliasNode:
		return "alias"
	}
	switch n.Tag {
	case "!!int", "!!float":
		return "number"
	case "!!bool":
		return "bool"
	case "!!null":
		return "null"
	}
	return "string"
}

// yamlChildren are n's members or items; end is n's last line.
func yamlChildren(ls *lines, n *yaml.Node, end int) []*Node {
	if n.Style&yaml.FlowStyle != 0 {
		return nil
	}
	type item struct {
		seg   string
		start int
		val   *yaml.Node
	}
	var items []item
	switch n.Kind {
	case yaml.MappingNode:
		for i := 0; i+1 < len(n.Content); i += 2 {
			items = append(items, item{keySeg(n.Content[i].Value), n.Content[i].Line, n.Content[i+1]})
		}
	case yaml.SequenceNode:
		for i, v := range n.Content {
			items = append(items, item{fmt.Sprintf("[%d]", i), yamlStart(v), v})
		}
	}
	var out []*Node
	for i, it := range items {
		e := end
		if i+1 < len(items) {
			e = items[i+1].start - 1
		}
		e = trimYAML(ls, it.start, e)
		c := &Node{Kind: yamlKind(it.val), Seg: it.seg, Start: it.start, End: e}
		switch it.val.Kind {
		case yaml.ScalarNode:
			c.Note = clip(it.val.Value, 40)
		case yaml.SequenceNode:
			c.Note = fmt.Sprintf("[%d]", len(it.val.Content))
		case yaml.AliasNode:
			c.Note = "*" + it.val.Value
		}
		c.Children = yamlChildren(ls, it.val, e)
		out = append(out, c)
	}
	return out
}

// trimYAML is end moved up past blank, comment and --- lines.
func trimYAML(ls *lines, start, end int) int {
	for end > start {
		s := strings.TrimSpace(ls.text(end))
		if s != "" && !strings.HasPrefix(s, "#") && s != "---" && s != "..." {
			break
		}
		end--
	}
	return end
}
