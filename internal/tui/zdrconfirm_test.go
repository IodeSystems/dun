package tui

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/iodesystems/dun/internal/dunconfig"
)

// /model and a model that cannot honour zero data retention
// (zdrconfirm.go): its rows say "no ZDR", a pick of one asks first (Cancel
// on the left, Use it on the right), and the yes restarts the engine with
// --data off; a model that honours ZDR switches at once, back on it.
func TestModelPicker_NoZDRConfirmed(t *testing.T) {
	t.Setenv("DUN_HOME", t.TempDir())
	for _, op := range []dunconfig.ProviderOp{
		{Op: "login", Name: "openai", URL: "https://api.openai.test/v1", Key: "sk-1"},
		{Op: "login", Name: "local", URL: "http://127.0.0.1:8000/v1"},
	} {
		if _, err := dunconfig.ApplyProviderOp(op); err != nil {
			t.Fatal(err)
		}
	}
	open := func() (tuiModel, *recWC) {
		rec := &recWC{}
		m := newTUIModel(&dunProc{stdin: rec}, ".")
		m.model, m.url, m.provider = "q", "http://127.0.0.1:8000/v1", "local"
		m.openModelPicker("")
		m.addModelRows(modelFetchMsg{provider: "openai", ids: []string{"gpt-x"}, noZDR: true})
		m.addModelRows(modelFetchMsg{provider: "local", ids: []string{"q", "r"}})
		m.modelScope = ""
		return m, rec
	}
	m, rec := open()
	panel := stripANSI(m.modelPanel())
	for _, line := range strings.Split(panel, "\n") {
		if strings.Contains(line, "gpt-x") != strings.Contains(line, noZDRMark) {
			t.Errorf("mark on the wrong row: %q", line)
		}
	}
	m.models.query.SetValue("gpt")
	m = pick(m, "enter")
	if !strings.Contains(m.confirm.q, "gpt-x can't honour zero data retention: openai may keep this session's data") ||
		!strings.HasSuffix(m.confirm.q, "esc cancel · enter use it") {
		t.Fatalf("asked %q", m.confirm.q)
	}
	if rec.Len() != 0 {
		t.Fatalf("switched before the yes: %s", rec.String())
	}
	nm, _ := m.updateConfirm(tea.KeyPressMsg{Code: tea.KeyEnter})
	m = nm.(tuiModel)
	if got := rec.String(); !strings.Contains(got, `"restart"`) || !strings.Contains(got, `"--data","off"`) || !strings.Contains(got, `"gpt-x"`) {
		t.Errorf("restart sent %s", got)
	}
	if m.opts.Data != "off" || !strings.Contains(m.switchNote, "without zero data retention") {
		t.Errorf("data %q, note %q", m.opts.Data, m.switchNote)
	}
	// The next switch, to a model that honours ZDR: at once, on ZDR.
	rec.Reset()
	cmd := m.switchModel(dunconfig.ProviderConfig{Name: "local", URL: "http://127.0.0.1:8000/v1"}, "r", false)
	_ = cmd
	if got := rec.String(); !strings.Contains(got, `"restart"`) || strings.Contains(got, "--data") || m.confirm.q != "" {
		t.Errorf("a ZDR model: %s (asked %q)", got, m.confirm.q)
	}

	// Cancel (esc, or any key but enter) keeps the model in use.
	m, rec = open()
	m.models.query.SetValue("gpt")
	m = pick(m, "enter")
	nm, _ = m.updateConfirm(tea.KeyPressMsg{Code: tea.KeyEscape})
	m = nm.(tuiModel)
	if rec.Len() != 0 || m.model != "q" || m.confirm.q != "" {
		t.Errorf("cancelled, yet %s, model %q", rec.String(), m.model)
	}
}

// A ZDR gateway's list marking one model zdr false: that row says "no
// ZDR" and a pick of it asks; the gateway's other models do not.
func TestModelPicker_GatewayModelNoZDR(t *testing.T) {
	t.Setenv("DUN_HOME", t.TempDir())
	if _, err := dunconfig.ApplyProviderOp(dunconfig.ProviderOp{Op: "login", Name: "gw", URL: "http://127.0.0.1:8000/v1"}); err != nil {
		t.Fatal(err)
	}
	m := newTUIModel(&dunProc{stdin: &recWC{}}, ".")
	m.model, m.url, m.provider = "q", "http://127.0.0.1:8000/v1", "gw"
	m.openModelPicker("")
	m.addModelRows(modelFetchMsg{provider: "gw", ids: []string{"q", "remote-x"}, noZDRIDs: []string{"remote-x"}})
	for _, line := range strings.Split(stripANSI(m.modelPanel()), "\n") {
		if strings.Contains(line, "remote-x") != strings.Contains(line, noZDRMark) {
			t.Errorf("mark on the wrong row: %q", line)
		}
	}
	m.models.query.SetValue("remote")
	m = pick(m, "enter")
	if !strings.Contains(m.confirm.q, "remote-x can't honour zero data retention") {
		t.Fatalf("asked %q", m.confirm.q)
	}
}

// A blessed model (ctrl+b on its row, or /model bless): its row says "no
// ZDR · blessed", a pick of it switches at once with --data off, unasked;
// unblessed, it is asked about again. A blessed provider marks each of its
// no-ZDR models so.
func TestModelPicker_Blessed(t *testing.T) {
	t.Setenv("DUN_HOME", t.TempDir())
	if _, err := dunconfig.ApplyProviderOp(dunconfig.ProviderOp{Op: "login", Name: "openai", URL: "https://api.openai.test/v1", Key: "sk-1"}); err != nil {
		t.Fatal(err)
	}
	rec := &recWC{}
	m := newTUIModel(&dunProc{stdin: rec}, ".")
	m.model, m.url, m.provider = "q", "http://127.0.0.1:8000/v1", "local"
	m.openModelPicker("")
	m.addModelRows(modelFetchMsg{provider: "openai", ids: []string{"gpt-x", "gpt-y"}, noZDR: true})
	m.modelScope = ""
	m.models.query.SetValue("gpt-x")
	if !strings.Contains(m.modelHint(), "ctrl+b bless") {
		t.Errorf("hint %q", m.modelHint())
	}
	m = pick(m, "ctrl+b")
	if p, _ := dunconfig.LoadConfig().Named("openai"); len(p.BlessedModels) != 1 || p.BlessedModels[0] != "gpt-x" {
		t.Fatalf("not saved: %+v", p)
	}
	m.models.query.SetValue("")
	panel := stripANSI(m.modelPanel())
	for _, line := range strings.Split(panel, "\n") {
		switch {
		case strings.Contains(line, "gpt-x") && !strings.Contains(line, "no ZDR · blessed"),
			strings.Contains(line, "gpt-y") && (strings.Contains(line, "blessed") || !strings.Contains(line, "no ZDR")):
			t.Errorf("marks: %q", line)
		}
	}
	m.models.query.SetValue("gpt-x")
	m = pick(m, "enter")
	if m.confirm.q != "" {
		t.Fatalf("a blessed model asked %q", m.confirm.q)
	}
	if got := rec.String(); !strings.Contains(got, `"--data","off"`) || !strings.Contains(got, `"gpt-x"`) || !strings.Contains(m.switchNote, "(blessed)") {
		t.Errorf("restart %s, note %q", got, m.switchNote)
	}

	// /model unbless: asked about again.
	modelSlash(&m, []string{"unbless", "openai/gpt-x"})
	if m.rowBlessed(modelRow{"openai", "gpt-x"}) {
		t.Fatal("still blessed")
	}
	rec.Reset()
	m.switchModel(dunconfig.ProviderConfig{Name: "openai", URL: "https://api.openai.test/v1"}, "gpt-x", false)
	if !strings.Contains(m.confirm.q, "can't honour zero data retention") || rec.Len() != 0 {
		t.Fatalf("unblessed, not asked: %q %s", m.confirm.q, rec.String())
	}
	m.confirm.q = ""

	// /model bless <provider>: every no-ZDR model of it is blessed.
	modelSlash(&m, []string{"bless", "openai"})
	if !m.rowBlessed(modelRow{"openai", "gpt-y"}) {
		t.Fatal("the provider's blessing does not mark its models")
	}
	if p, _ := dunconfig.LoadConfig().Named("openai"); !p.Blessed {
		t.Fatalf("not saved: %+v", p)
	}
}
