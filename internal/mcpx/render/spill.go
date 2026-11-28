package render

import (
	"errors"
	"fmt"
	"path/filepath"

	"github.com/iodesystems/dun/internal/mcpx/protocol"
)

// Spill is the server's half of out_dir (docs/mcpx-protocol.md "Files"):
// each image or audio block's data, each embedded resource's blob, and
// each text (a text block's, an embedded resource's) over inlineMax bytes
// is written into outDir as <tool>-<n>.<ext>, never over a file there. A
// written block keeps its type and mimeType, loses its payload and gains
// Path; res.Files lists the files in content order. inlineMax 0 is
// protocol.DefaultInlineMax. outDir must be absolute; it is made 0700.
func Spill(res Result, outDir, tool string, inlineMax int) (Result, error) {
	if !filepath.IsAbs(outDir) {
		return res, errors.New("out_dir must be an absolute directory")
	}
	if inlineMax <= 0 {
		inlineMax = protocol.DefaultInlineMax
	}
	s := &spiller{o: Options{Tool: tool, OutDir: outDir}}
	blocks := make([]Block, len(res.Content))
	copy(blocks, res.Content)
	for i := range blocks {
		b := &blocks[i]
		switch b.Type {
		case "text":
			if len(b.Text) <= inlineMax {
				continue
			}
			mt := b.MimeType
			if mt == "" {
				mt = "text/plain"
			}
			f, err := s.write(mt, []byte(b.Text))
			if err != nil {
				return res, err
			}
			b.Text, b.Path = "", f.Path
		case "image", "audio":
			if b.Data == "" {
				continue
			}
			raw, err := decode(b.Data, DefaultMaxBytes)
			if err != nil {
				return res, fmt.Errorf("%s block: %w", b.Type, err)
			}
			f, err := s.write(b.MimeType, raw)
			if err != nil {
				return res, err
			}
			b.Data, b.Path = "", f.Path
		case "resource":
			if b.Resource == nil {
				continue
			}
			cp := *b.Resource
			var data []byte
			mt := cp.MimeType
			switch {
			case cp.Blob != "":
				raw, err := decode(cp.Blob, DefaultMaxBytes)
				if err != nil {
					return res, fmt.Errorf("resource %s: %w", cp.URI, err)
				}
				data = raw
			case len(cp.Text) > inlineMax:
				data = []byte(cp.Text)
				if mt == "" {
					mt = "text/plain"
				}
			default:
				continue
			}
			f, err := s.write(mt, data)
			if err != nil {
				return res, err
			}
			cp.Blob, cp.Text, cp.Path = "", "", f.Path
			b.Resource = &cp
		}
	}
	res.Content = blocks
	res.Files = append(append([]File(nil), res.Files...), s.files...)
	return res, nil
}
