package ragd

import (
	"fmt"
	"os/exec"

	"github.com/iodesystems/raglit"

	"github.com/iodesystems/dun/internal/dunconfig"
	"github.com/iodesystems/dun/proto"
)

// Roles is the facets resolved to endpoints, and what each one is.
type Roles struct {
	Models raglit.Models
	// Said is one line per role: its model and provider, or why it is off.
	Said []string
	// CapsDir is the capability store (<home>/capabilities), where the role
	// probes record what they measured; dund reads the embed dimension
	// from it. Empty: not read.
	CapsDir string
	// EmbedDefault: the embed role is the default model, not a facet's
	// (ResolveServed); a refusal of it at runtime turns embed off.
	EmbedDefault bool
	// Stages are the four model stages as resolved, for dun ps and /rag
	// projects (Stages).
	Stages []proto.RagStage
}

// Resolve turns the config's retrieval roles into raglit's model roles, by
// dunconfig's resolver (the one the session's models use): a facet names a
// saved provider (its URL and key are used) or none (the active one). With
// no embed facet, embed is DefaultEmbedModel on the active provider (Resolve
// trusts that; ResolveServed drops it where the provider lacks it); with no
// vision facet, vision is the old vision_model. A role that is absent, or
// names a provider that is not saved, is off.
func Resolve(cfg dunconfig.DunConfig) Roles {
	var r Roles
	role := func(name string, dst *raglit.ModelRole, off string) {
		f := cfg.Resolve(name, nil, nil)
		switch {
		case f.On():
			*dst = raglit.ModelRole{BaseURL: f.URL, APIKey: f.Key, Model: f.Model}
			r.Said = append(r.Said, fmt.Sprintf("%s: %s on %s", name, f.Model, f.Provider))
		case f.Off != "":
			r.Said = append(r.Said, fmt.Sprintf("%s: off (%s; %s)", name, f.Off, off))
		default:
			r.Said = append(r.Said, name+": off ("+off+")")
		}
	}
	role(dunconfig.FacetEmbed, &r.Models.Embed, "search by text only")
	role(dunconfig.FacetVision, &r.Models.Vision, "no OCR by a model; tesseract if it is installed")
	role(dunconfig.FacetSegment, &r.Models.Segment, "the vision model segments, else rules")
	role(dunconfig.FacetIdentity, &r.Models.Identity, "no captions or tags from a model")
	r.Stages = Stages(cfg, hasTesseract())
	for _, name := range cfg.UnknownFacets() {
		r.Said = append(r.Said, name+": not a role dund knows; ignored")
	}
	return r
}

// stageSpec is a retrieval stage: its facet, what happens without a model,
// and the config key that sets it.
var stageSpec = []struct{ name, effect string }{
	{dunconfig.FacetEmbed, "text search only"},
	{dunconfig.FacetSegment, "rule-based"},
	{dunconfig.FacetIdentity, "no summaries"},
	{dunconfig.FacetVision, "no OCR"},
}

// StageNames are the retrieval stages in the order they are shown.
func StageNames() []string {
	out := make([]string, len(stageSpec))
	for i, s := range stageSpec {
		out[i] = s.name
	}
	return out
}

func hasTesseract() bool {
	_, err := exec.LookPath("tesseract")
	return err == nil
}

// Stages is the retrieval stages (embed, segment, identity, vision) of cfg:
// each is explicit, on a model or off. There is no automatic fallback to a
// tier. tesseract: it is installed, so a vision stage that is off still
// reads text from images.
func Stages(cfg dunconfig.DunConfig, tesseract bool) []proto.RagStage {
	out := make([]proto.RagStage, 0, len(stageSpec))
	for _, sp := range stageSpec {
		f := cfg.Resolve(sp.name, nil, nil)
		st := proto.RagStage{Name: sp.name, Key: "facets." + sp.name, Effect: sp.effect}
		if f.On() {
			st.On, st.Model, st.Provider, st.Effect = true, f.Model, f.Provider, ""
		} else {
			st.Why = f.Off
			if sp.name == dunconfig.FacetVision {
				if tesseract {
					st.Stand = "tesseract"
				}
			}
		}
		out = append(out, st)
	}
	return out
}
