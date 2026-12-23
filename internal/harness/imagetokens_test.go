package harness

import (
	"bytes"
	"image"
	"image/png"
	"strings"
	"testing"

	"github.com/iodesystems/agentkit/agent"
	"github.com/iodesystems/agentkit/llm"

	"github.com/iodesystems/dun/internal/tokenmeter"
)

func pngPart(t *testing.T, w, h int) llm.ContentPart {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewGray(image.Rect(0, 0, w, h))); err != nil {
		t.Fatal(err)
	}
	return llm.ImageData("image/png", buf.Bytes())
}

func TestImageFamily(t *testing.T) {
	parallel(t)
	for _, c := range []struct {
		dialect, model string
		want           tokenmeter.ImageFamily
	}{
		{llm.DialectAnthropic, "anything", tokenmeter.ImagesAnthropic},
		{"", "anthropic/claude-sonnet-4.5", tokenmeter.ImagesAnthropic},
		{llm.DialectOpenAI, "whatever", tokenmeter.ImagesOpenAI},
		{llm.DialectOpenRouter, "openai/gpt-4o", tokenmeter.ImagesOpenAI},
		{"", "o4-mini", tokenmeter.ImagesOpenAI},
		{llm.DialectLlamaCpp, "qwen2.5-vl-7b-instruct", tokenmeter.ImagesOther},
		{"", "", tokenmeter.ImagesOther},
	} {
		if got := imageFamily(c.dialect, c.model); got != c.want {
			t.Errorf("imageFamily(%q, %q) = %d, want %d", c.dialect, c.model, got, c.want)
		}
	}
}

// The image's size is read from the part as sent; a URL or bytes that are
// not an image fall back to the family's largest.
func TestImageTokens_SizeFromThePart(t *testing.T) {
	parallel(t)
	m := llm.Message{Role: "user", Parts: []llm.ContentPart{
		llm.TextPart("look [image 1: a.png 1000×750]"), pngPart(t, 1000, 750)}}
	if got, want := imageTokens(tokenmeter.ImagesAnthropic, m), tokenmeter.ImageTokens(tokenmeter.ImagesAnthropic, 1000, 750); got != want || want != 1000 {
		t.Errorf("1000×750 to Claude: %d tokens, want %d (= 1000)", got, want)
	}
	url := llm.Message{Role: "user", Parts: []llm.ContentPart{
		{Type: "image_url", ImageURL: &llm.ImageURL{URL: "https://example.com/x.png"}},
		llm.ImageData("image/png", []byte("not a png")),
	}}
	if got, want := imageTokens(tokenmeter.ImagesOpenAI, url), 2*tokenmeter.ImageTokens(tokenmeter.ImagesOpenAI, 0, 0); got != want {
		t.Errorf("unknown sizes: %d tokens, want %d", got, want)
	}
	if got := imageTokens(tokenmeter.ImagesOther, llm.Message{Role: "user", Content: "text only"}); got != 0 {
		t.Errorf("no image: %d tokens", got)
	}
}

// The bug (aw4 i_1m5r9btxg36krbk8ymch8k): a user turn with an image is
// rendered as Parts with Content empty, so its estimate was 0, text and
// image both. Now both count, and a new image in an anchored build's tail
// is in the tail's size.
func TestMsgEstimate_CountsAnImageMessage(t *testing.T) {
	parallel(t)
	var m tokenmeter.Meter
	text := strings.Repeat("t", 400)
	img := llm.Message{Role: "user", Parts: []llm.ContentPart{llm.TextPart(text), pngPart(t, 1568, 1568)}}
	want := m.Estimate(text) + tokenmeter.ImageTokens(tokenmeter.ImagesAnthropic, 1568, 1568)
	if got := msgEstimate(&m, tokenmeter.ImagesAnthropic, img); got != want {
		t.Fatalf("msgEstimate = %d, want text %d + image = %d", got, m.Estimate(text), want)
	}

	tools := tokenmeter.Sig{1}
	prior := []llm.Message{{Role: "system", Content: "sys"}, {Role: "user", Content: strings.Repeat("a", 40_000)}}
	m.NoteBuild(40_000, 10_000)
	m.NoteBuildSigs(basisSigs(prior), tools)
	m.NoteUsage(agent.TokenUsage{Processed: 10_000})
	grown := append(append([]llm.Message{}, prior...), img)
	tail := msgEstimate(&m, tokenmeter.ImagesAnthropic, img)
	b := responseBasis(&m, tokenmeter.ImagesAnthropic, grown, basisSigs(grown), tools, 10_000+tail)
	if !b.Anchored || b.Tail != tail || tail < 3000 {
		t.Errorf("anchored build with a new image: %+v, want a tail of %d (the image's ~3,279 in it)", b, tail)
	}
}
