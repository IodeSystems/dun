package harness

import (
	"encoding/base64"
	"image"
	"strings"

	"github.com/iodesystems/agentkit/llm"

	"github.com/iodesystems/dun/internal/tokenmeter"
)

// imagetokens.go — the prompt estimate's share for images (aw4
// i_1m5r9btxg36krbk8ymch8k). The chars/token fit counts no image, so a
// newly attached one added 0 to the estimate, to /context's "in use" and
// to the generation budget. Each image part in a built message is priced
// by tokenmeter.ImageTokens at the size it is sent at: the bytes in the
// part are already fitted to imageEdge (prepareImage), so their header
// gives the size the provider prices.

// imageFamily is whose image pricing the session's model follows: by
// dialect, or by a model id naming the family (an OpenRouter or proxy id
// like "anthropic/claude-…" or "openai/gpt-4o").
func imageFamily(dialect, model string) tokenmeter.ImageFamily {
	id := strings.ToLower(model)
	if dialect == llm.DialectAnthropic || strings.Contains(id, "claude") {
		return tokenmeter.ImagesAnthropic
	}
	if i := strings.LastIndex(id, "/"); i >= 0 {
		id = id[i+1:]
	}
	if dialect == llm.DialectOpenAI || strings.HasPrefix(id, "gpt-") || strings.HasPrefix(id, "chatgpt-") ||
		len(id) >= 2 && id[0] == 'o' && id[1] >= '1' && id[1] <= '9' {
		return tokenmeter.ImagesOpenAI
	}
	return tokenmeter.ImagesOther
}

// imageFamily is the family of this session's model.
func (h *Harness) imageFamily() tokenmeter.ImageFamily {
	return imageFamily(namedDialect(h.client), h.cfg.Vision.Model)
}

// imageTokens is the estimate for the image parts of one message.
func imageTokens(f tokenmeter.ImageFamily, m llm.Message) int {
	n := 0
	for _, p := range m.Parts {
		if p.Type == "image_url" && p.ImageURL != nil {
			w, h := imageSize(p.ImageURL.URL)
			n += tokenmeter.ImageTokens(f, w, h)
		}
	}
	return n
}

// imageSize reads the size of an inline (data: URI) image from its header;
// 0, 0 when it is not inline or not readable, which ImageTokens prices as
// the largest image the family takes. DecodeConfig reads only the header,
// so this decodes a few hundred bytes of base64, not the image.
func imageSize(uri string) (w, h int) {
	_, data, ok := strings.Cut(uri, ";base64,")
	if !ok || !strings.HasPrefix(uri, "data:") {
		return 0, 0
	}
	cfg, _, err := image.DecodeConfig(base64.NewDecoder(base64.StdEncoding, strings.NewReader(data)))
	if err != nil {
		return 0, 0
	}
	return cfg.Width, cfg.Height
}
