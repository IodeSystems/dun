package tokenmeter

import "testing"

func TestImageTokens(t *testing.T) {
	for _, c := range []struct {
		name string
		f    ImageFamily
		w, h int
		want int
	}{
		// 1000×1000 / 750 = 1333.3
		{"anthropic small", ImagesAnthropic, 1000, 1000, 1334},
		// 3136×1568 fits to 1568×784: 1,229,312 / 750
		{"anthropic fit", ImagesAnthropic, 3136, 1568, 1640},
		{"anthropic unknown", ImagesAnthropic, 0, 0, 3279},
		// OpenAI's own examples: 1024×1024 → 768×768, 4 tiles = 765;
		// 2048×4096 → 1024×2048 → 768×1536, 6 tiles = 1105.
		{"openai square", ImagesOpenAI, 1024, 1024, 765},
		{"openai tall", ImagesOpenAI, 2048, 4096, 1105},
		{"openai tiny", ImagesOpenAI, 100, 100, 255},
		{"openai unknown", ImagesOpenAI, -1, 0, 765},
		{"other", ImagesOther, 10, 10, OtherImageTokens},
	} {
		if got := ImageTokens(c.f, c.w, c.h); got != c.want {
			t.Errorf("%s: ImageTokens(%d, %d) = %d, want %d", c.name, c.w, c.h, got, c.want)
		}
	}
}
