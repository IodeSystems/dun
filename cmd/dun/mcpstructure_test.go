package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// rpcLines is the server's answers to the requests, by id.
func rpcLines(t *testing.T, args []string, reqs ...string) (map[int]map[string]any, string) {
	t.Helper()
	var out, errw bytes.Buffer
	if code := mcpStructureCmd(args, strings.NewReader(strings.Join(reqs, "\n")+"\n"), &out, &errw); code != 0 {
		t.Fatalf("exit %d: %s", code, errw.String())
	}
	got := map[int]map[string]any{}
	for _, l := range strings.Split(strings.TrimSpace(out.String()), "\n") {
		var m map[string]any
		if err := json.Unmarshal([]byte(l), &m); err != nil {
			t.Fatalf("%q: %v", l, err)
		}
		id, _ := m["id"].(float64)
		got[int(id)] = m
	}
	return got, errw.String()
}

func toolText(t *testing.T, m map[string]any) (string, bool) {
	t.Helper()
	res, _ := m["result"].(map[string]any)
	content, _ := res["content"].([]any)
	if len(content) != 1 {
		t.Fatalf("no content: %v", m)
	}
	isErr, _ := res["isError"].(bool)
	return content[0].(map[string]any)["text"].(string), isErr
}

func call(id int, tool string, args map[string]any) string {
	b, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": id, "method": "tools/call", "params": map[string]any{"name": tool, "arguments": args}})
	return string(b)
}

func TestMCPStructure(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "a.json"), []byte("{\n  \"k\": 1\n}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(t.TempDir(), "x.json")
	if err := os.WriteFile(outside, []byte(`{"k": 1}`), 0o644); err != nil {
		t.Fatal(err)
	}
	got, _ := rpcLines(t, []string{"--root", root},
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18"}}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`,
		call(3, "doc_outline", map[string]any{"address": "a.json"}),
		call(4, "doc_edit", map[string]any{"address": "a.json#k", "text": `"k": 2`}),
		call(5, "doc_read", map[string]any{"address": outside}),
		call(6, "doc_edit", map[string]any{"address": "a.json#k", "text": `"k": `}),
	)
	init, _ := got[1]["result"].(map[string]any)
	if ins, _ := init["instructions"].(string); !strings.Contains(ins, "doc_outline first") {
		t.Errorf("instructions: %q", ins)
	}
	tools, _ := got[2]["result"].(map[string]any)["tools"].([]any)
	var names []string
	for _, tl := range tools {
		names = append(names, tl.(map[string]any)["name"].(string))
	}
	if strings.Join(names, ",") != "doc_outline,doc_read,doc_edit" {
		t.Errorf("tools: %v", names)
	}
	if text, isErr := toolText(t, got[3]); isErr || !strings.Contains(text, "#k  number  L2  1") {
		t.Errorf("outline: %q", text)
	}
	if text, isErr := toolText(t, got[4]); isErr || !strings.HasPrefix(text, "edited a.json#k") {
		t.Errorf("edit: %q", text)
	}
	if text, isErr := toolText(t, got[5]); !isErr || !strings.Contains(text, "outside the root") {
		t.Errorf("outside: %q", text)
	}
	if text, isErr := toolText(t, got[6]); !isErr || !strings.Contains(text, "not valid JSON") {
		t.Errorf("broken: %q", text)
	}
	if b, _ := os.ReadFile(filepath.Join(root, "a.json")); string(b) != "{\n  \"k\": 2\n}\n" {
		t.Errorf("a.json: %q", b)
	}
}

// --plan allows the plan file, as $DUN_PLAN, and checks its edits.
func TestMCPStructure_Plan(t *testing.T) {
	root := t.TempDir()
	plan := filepath.Join(t.TempDir(), "s.plan", "plan.md")
	if err := os.MkdirAll(filepath.Dir(plan), 0o755); err != nil {
		t.Fatal(err)
	}
	text := "# Plan: g\n\n## 1 [ ] one\ndone when: it works\n\n## 2 [ ] two\nneeds: 1\ndone when: it works\n"
	if err := os.WriteFile(plan, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	got, _ := rpcLines(t, []string{"--root=" + root, "--plan", plan},
		call(1, "doc_edit", map[string]any{"address": "$DUN_PLAN", "old_text": "## 2 [ ]", "new_text": "## 2 [>]"}),
		call(2, "doc_read", map[string]any{"address": "$DUN_PLAN#'1 [ ] one'"}),
	)
	if text, isErr := toolText(t, got[1]); !isErr || !strings.Contains(text, "step 2 cannot start: needs 1") {
		t.Errorf("plan edit: %q", text)
	}
	if text, isErr := toolText(t, got[2]); isErr || !strings.Contains(text, "done when: it works") {
		t.Errorf("plan read: %q", text)
	}
	if b, _ := os.ReadFile(plan); string(b) != text {
		t.Errorf("plan changed: %q", b)
	}
}

// A step the text marks done: the host runs its done-when command and
// refuses the edit when it fails, so the file keeps the step open; when it
// passes, the edit lands.
func TestMCPStructure_PlanDoneWhen(t *testing.T) {
	plan := filepath.Join(t.TempDir(), "s.plan", "plan.md")
	for _, tc := range []struct {
		name, cmd string
		wantErr   bool
	}{
		{"it fails", "exit 3", true},
		{"it passes", "true", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			text := "# Plan: g\n\n## 1 [ ] one\ndone when: `" + tc.cmd + "`\n"
			if err := os.MkdirAll(filepath.Dir(plan), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(plan, []byte(text), 0o644); err != nil {
				t.Fatal(err)
			}
			got, _ := rpcLines(t, []string{"--root=" + root, "--plan", plan},
				call(1, "doc_edit", map[string]any{"address": "$DUN_PLAN",
					"old_text": "## 1 [ ] one", "new_text": "## 1 [x] one\naccount: it is done"}))
			out, isErr := toolText(t, got[1])
			if isErr != tc.wantErr {
				t.Fatalf("edit: isError %v, %q", isErr, out)
			}
			b, _ := os.ReadFile(plan)
			if !tc.wantErr {
				if !strings.Contains(string(b), "## 1 [x] one") {
					t.Errorf("the plan:\n%s", b)
				}
				return
			}
			if !strings.Contains(out, tc.cmd) {
				t.Errorf("the refusal names no command: %q", out)
			}
			if string(b) != text {
				t.Errorf("the edit landed anyway:\n%s", b)
			}
		})
	}
}

// The root rule through the CLI host: the plan's root step (the one no
// other step needs) does not close on an agent's account alone when its
// done when names no command, and a deeper step's does. This is the only
// test that reads the root off the plan file itself — the validator's test
// supplies its own root func, and the done-when test's root step names a
// command, which RootRule lets through before the root is consulted. So a
// planRoot that returned "" would pass those and fail here.
func TestMCPStructure_PlanRootRule(t *testing.T) {
	plan := filepath.Join(t.TempDir(), "s.plan", "plan.md")
	// One step, so it is the root: nothing else needs it.
	text := "# Plan: g\n\n## 1 [ ] one\ndone when: it works\n"
	if err := os.MkdirAll(filepath.Dir(plan), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(plan, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	got, _ := rpcLines(t, []string{"--root=" + root, "--plan", plan},
		call(1, "doc_edit", map[string]any{"address": "$DUN_PLAN",
			"old_text": "## 1 [ ] one", "new_text": "## 1 [x] one\naccount: it is done"}))
	out, isErr := toolText(t, got[1])
	if !isErr {
		t.Fatalf("closing the root step on an account alone: %q", out)
	}
	if !strings.Contains(out, "stays open") {
		t.Errorf("the refusal does not name the root rule: %q", out)
	}
	if b, _ := os.ReadFile(plan); string(b) != text {
		t.Errorf("the edit landed anyway:\n%s", b)
	}
}

func TestMCPStructure_Flags(t *testing.T) {
	var out, errw bytes.Buffer
	if code := mcpStructureCmd([]string{"--nope"}, strings.NewReader(""), &out, &errw); code != 2 || !strings.Contains(errw.String(), `no flag "--nope"`) {
		t.Errorf("exit %d: %s", code, errw.String())
	}
	errw.Reset()
	if code := mcpStructureCmd([]string{"--root", filepath.Join(t.TempDir(), "missing")}, strings.NewReader(""), &out, &errw); code != 1 {
		t.Errorf("missing root: exit %d", code)
	}
	out.Reset()
	if code := mcpCmd([]string{"structure", "--help"}, strings.NewReader(""), &out, &errw); code != 0 || !strings.Contains(out.String(), "doc_outline") {
		t.Errorf("help: %d %s", code, out.String())
	}
}
