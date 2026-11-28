package outline

import (
	"bytes"
	"encoding/xml"
	"errors"
	"io"
	"strings"

	"golang.org/x/net/html"
)

// HTML elements that have no end tag, and those an equal sibling closes
// (<li> closes an open <li>).
var (
	htmlVoid = map[string]bool{"area": true, "base": true, "br": true, "col": true, "embed": true, "hr": true, "img": true,
		"input": true, "link": true, "meta": true, "source": true, "track": true, "wbr": true, "param": true, "keygen": true}
	htmlSelfClose = map[string]bool{"li": true, "p": true, "dt": true, "dd": true, "tr": true, "td": true, "th": true,
		"option": true, "thead": true, "tbody": true}
)

// markupSeg is an element's segment: div#main with an id, else div.first-class.
func markupSeg(name, id, class string) string {
	switch {
	case id != "":
		return name + "#" + id
	case strings.TrimSpace(class) != "":
		return name + "." + strings.Fields(class)[0]
	}
	return name
}

// parseHTML: x/net/html's tokenizer, a node per element (the kind is the
// tag), ids html/body/div#main. Void elements are leaves; an end tag
// closes the open elements up to its own; li, p, td and the like close an
// open sibling of their name.
func parseHTML(t *Tree, ls *lines) {
	z := html.NewTokenizer(bytes.NewReader(ls.src))
	stack := []*Node{t.Root}
	off := 0
	// An element closed by what follows it ends at its last non-space byte.
	closeTop := func(to int) {
		for to > 0 && strings.IndexByte(" \t\r\n", ls.src[to-1]) >= 0 {
			to--
		}
		n := stack[len(stack)-1]
		n.To = max(to, n.From)
		stack = stack[:len(stack)-1]
	}
	for {
		tt := z.Next()
		if tt == html.ErrorToken {
			break
		}
		from := off
		off += len(z.Raw())
		switch tt {
		case html.StartTagToken, html.SelfClosingTagToken:
			name, attrs := rawTag(z)
			if htmlSelfClose[name] {
				for i := len(stack) - 1; i > 0; i-- {
					if stack[i].Kind == name {
						for len(stack) > i {
							closeTop(from)
						}
						break
					}
					if !htmlSelfClose[stack[i].Kind] && stack[i].Kind != "span" && stack[i].Kind != "a" {
						break
					}
				}
			}
			n := &Node{Kind: name, Seg: markupSeg(name, attrs["id"], attrs["class"]), From: from, quiet: true}
			p := stack[len(stack)-1]
			p.Children = append(p.Children, n)
			if tt == html.SelfClosingTagToken || htmlVoid[name] {
				n.To = off
				continue
			}
			stack = append(stack, n)
		case html.EndTagToken:
			name, _ := rawTag(z)
			for i := len(stack) - 1; i > 0; i-- {
				if stack[i].Kind == name {
					for len(stack) > i+1 {
						closeTop(from)
					}
					closeTop(off)
					break
				}
			}
		}
	}
	for len(stack) > 1 {
		closeTop(len(ls.src))
	}
	extendToLines(t.Root, ls)
}

// rawTag is the current tag's name and attributes. Lowercased: HTML is not
// case sensitive.
func rawTag(z *html.Tokenizer) (string, map[string]string) {
	name, more := z.TagName()
	attrs := map[string]string{}
	for more {
		var k, v []byte
		k, v, more = z.TagAttr()
		attrs[string(k)] = string(v)
	}
	return string(name), attrs
}

// extendToLines widens an element that starts its line and ends its line
// to whole lines, so a node read and a node write see the same text.
func extendToLines(n *Node, ls *lines) {
	for _, c := range n.Children {
		a, _ := ls.span(ls.lineOf(c.From), ls.lineOf(c.From))
		_, b := ls.span(ls.lineOf(max(c.To-1, c.From)), ls.lineOf(max(c.To-1, c.From)))
		if strings.TrimSpace(string(ls.src[a:c.From])) == "" && strings.TrimSpace(string(ls.src[c.To:b])) == "" {
			c.From, c.To = a, b
		}
		extendToLines(c, ls)
	}
}

// parseXML: encoding/xml, strict, names as written (case kept); a node per
// element, ids project/PropertyGroup~2/TargetFramework.
func parseXML(t *Tree, ls *lines) error {
	d := xml.NewDecoder(bytes.NewReader(ls.src))
	d.Strict = true
	stack := []*Node{t.Root}
	for {
		from := int(d.InputOffset())
		tok, err := d.RawToken()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return err
		}
		off := int(d.InputOffset())
		switch e := tok.(type) {
		case xml.StartElement:
			name := e.Name.Local
			if e.Name.Space != "" {
				name = e.Name.Space + ":" + name
			}
			var id, class string
			for _, a := range e.Attr {
				switch a.Name.Local {
				case "id":
					id = a.Value
				case "class":
					class = a.Value
				}
			}
			n := &Node{Kind: name, Seg: markupSeg(name, id, class), From: from, quiet: true}
			p := stack[len(stack)-1]
			p.Children = append(p.Children, n)
			stack = append(stack, n)
		case xml.EndElement:
			if len(stack) > 1 {
				stack[len(stack)-1].To = off
				stack = stack[:len(stack)-1]
			}
		}
	}
	if len(stack) > 1 {
		return errors.New("an element is not closed")
	}
	extendToLines(t.Root, ls)
	return nil
}
