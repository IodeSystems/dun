package outline

import (
	"bytes"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
)

// parseCSV: no children; the note is the header and the row count.
func parseCSV(t *Tree, ls *lines, tab bool) error {
	r := csv.NewReader(bytes.NewReader(ls.src))
	if tab {
		r.Comma = '\t'
	}
	r.LazyQuotes, r.FieldsPerRecord, r.ReuseRecord = true, -1, true
	var header []string
	rows := 0
	for {
		rec, err := r.Read()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return err
		}
		if header == nil {
			header = append([]string(nil), rec...)
			continue
		}
		rows++
	}
	cols := make([]string, len(header))
	for i, h := range header {
		cols[i] = clip(h, 24)
	}
	head := strings.Join(cols, ", ")
	if len(head) > 300 {
		head = clip(head, 300)
	}
	t.Note = fmt.Sprintf("%d columns: %s; %d rows after the header", len(header), head, rows)
	return nil
}

// parseText is the fallback: blocks of lines. A block starts at a line
// after a blank one, or at an unindented line after indented ones (a
// Makefile target, an INI section). One block is no structure.
func parseText(t *Tree, ls *lines) {
	var blocks []*Node
	prevBlank, prevIndented := true, false
	for i := 1; i <= ls.n(); i++ {
		if ls.blank(i) {
			prevBlank = true
			continue
		}
		indented := indentOf(ls.text(i)) > 0
		if prevBlank || (prevIndented && !indented) || len(blocks) == 0 {
			if len(blocks) > 0 {
				b := blocks[len(blocks)-1]
				b.End = trimBlank(ls, b.Start, i-1)
			}
			blocks = append(blocks, &Node{Kind: "block", Start: i, Note: strconv.Quote(clip(strings.TrimSpace(ls.text(i)), 50))})
		}
		prevBlank, prevIndented = false, indented
	}
	if len(blocks) > 0 {
		b := blocks[len(blocks)-1]
		b.End = trimBlank(ls, b.Start, ls.n())
	}
	if len(blocks) < 2 {
		t.Note = "no structure found"
		return
	}
	for i, b := range blocks {
		b.Seg = fmt.Sprintf("block %d", i+1)
		b.quiet = true
	}
	t.Root.Children = blocks
}
