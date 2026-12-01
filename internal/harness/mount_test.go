package harness

import (
	"testing"

	"github.com/iodesystems/dun/internal/mcpserver"
)

func TestHarness_AddMount_DuplicateName(t *testing.T) {
	h := &Harness{
		cfg: Config{
			Exec: HostExec{Dir: "/tmp"},
			ExtraMounts: []mcpserver.MountSpec{
				{Source: "/a", Name: "dep1"},
			},
		},
	}
	err := h.AddMount("/tmp", "dep1")
	if err == nil {
		t.Fatal("expected error for duplicate mount name")
	}
	if got := err.Error(); got != `mount name "dep1" is already in use` {
		t.Errorf("got %q, want duplicate error", got)
	}
}

func TestHarness_AddMount_WithoutDocker(t *testing.T) {
	tmp := t.TempDir()
	h := &Harness{
		cfg: Config{
			Exec: HostExec{Dir: "/tmp"},
		},
	}
	err := h.AddMount(tmp, "extra")
	if err != nil {
		t.Fatalf("AddMount: %v", err)
	}
	if len(h.cfg.ExtraMounts) != 1 {
		t.Errorf("expected 1 mount, got %d", len(h.cfg.ExtraMounts))
	}
	if h.cfg.ExtraMounts[0].Name != "extra" {
		t.Errorf("got name %q, want %q", h.cfg.ExtraMounts[0].Name, "extra")
	}
}

func TestHarness_AddMount_WithDocker(t *testing.T) {
	tmp := t.TempDir()
	h := &Harness{
		cfg: Config{
			Exec: DockerExec{Dir: "/work", Image: "golang:1.23"},
		},
	}
	err := h.AddMount(tmp, "deps")
	if err != nil {
		t.Fatalf("AddMount: %v", err)
	}
	de, ok := h.cfg.Exec.(DockerExec)
	if !ok {
		t.Fatal("exec backend is no longer DockerExec")
	}
	if len(de.ExtraMounts) != 1 {
		t.Errorf("expected 1 mount on DockerExec, got %d", len(de.ExtraMounts))
	}
	if de.ExtraMounts[0].Name != "deps" {
		t.Errorf("got name %q, want %q", de.ExtraMounts[0].Name, "deps")
	}
}
