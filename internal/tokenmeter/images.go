package tokenmeter

// images.go — what an image costs the prompt.
//
// The chars/token fit sees no image: an attached image is a content part,
// not text, and before this it added 0 to every estimate. After a round the
// provider has priced, the anchor covers it (Anchor; harness responseBasis);
// a newly attached image is in the unpriced tail, so it is estimated here,
// by the provider family's own published formula, on the image AS SENT
// (after harness imageEdge's fit).

// ImageFamily says whose image pricing applies.
type ImageFamily int

const (
	// ImagesOther is any model whose image pricing is not known: a local
	// vision model, a proxy. Charged OtherImageTokens per image.
	ImagesOther ImageFamily = iota
	// ImagesAnthropic: Claude models.
	ImagesAnthropic
	// ImagesOpenAI: OpenAI's tiled pricing.
	ImagesOpenAI
)

// OtherImageTokens is what an image costs a model of ImagesOther, whatever
// its size. Conservative rather than typical: the common open vision models
// price by area, Qwen2/2.5-VL at one token per 28×28 px (14 px patches,
// merged 2×2), so a 1920×1080 screenshot is ~2,650 tokens and a 2048×1152
// one ~3,000; Llama 3.2 Vision is ~1,600 (four 560 px tiles), Gemma 3 a
// flat 256. An estimate that runs high only narrows the response, and the
// next round's priced count (the anchor) replaces it.
const OtherImageTokens = 3000

// Edges the families fit an image to. An image whose size cannot be read
// (a URL, a header we do not decode) is taken as edge×edge: the largest
// the family takes, so the guess errs high.
const (
	anthropicEdge = 1568
	openAIEdge    = 2048
	openAIShort   = 768
)

// ImageTokens estimates one image of w×h px for family f. w or h <= 0 is an
// image of unknown size: the family's largest.
//
//   - Anthropic: w*h/750 after the fit to a 1568 px long edge (Anthropic's
//     vision docs: tokens ≈ width × height / 750).
//   - OpenAI (detail high/auto): fit within 2048×2048, then the short side
//     to 768, then 85 + 170 per 512 px tile.
//   - Others: OtherImageTokens.
func ImageTokens(f ImageFamily, w, h int) int {
	switch f {
	case ImagesAnthropic:
		if w <= 0 || h <= 0 {
			w, h = anthropicEdge, anthropicEdge
		}
		w, h = fit(w, h, anthropicEdge)
		return (w*h + 749) / 750
	case ImagesOpenAI:
		if w <= 0 || h <= 0 {
			w, h = openAIEdge, openAIEdge
		}
		w, h = fit(w, h, openAIEdge)
		if short := min(w, h); short > openAIShort {
			w, h = w*openAIShort/short, h*openAIShort/short
		}
		tiles := ((w + 511) / 512) * ((h + 511) / 512)
		return 85 + 170*tiles
	default:
		return OtherImageTokens
	}
}

// fit scales w×h down so its long side is at most edge; never up.
func fit(w, h, edge int) (int, int) {
	if long := max(w, h); long > edge {
		return max(1, w*edge/long), max(1, h*edge/long)
	}
	return w, h
}
