package harness

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/iodesystems/agentkit/llm"

	"github.com/iodesystems/dun/internal/foldfix"
)

// The near-loop has to be precise both ways, as the loop guard does: these
// pin the measured loop AND the iteration it must leave alone.

func TestNearTokens_DigitsInArgsOnly(t *testing.T) {
	parallel(t)
	a := nearTokens("gcc -E d146.c | tail -3", true)
	b := nearTokens("gcc -E d147.c | tail -3", true)
	if s := nearSim(a, b); s != 1 {
		t.Errorf("args differing by a number: %.2f, want 1", s)
	}
	r1 := nearTokens("Results: 66 0 34", false)
	r2 := nearTokens("Results: 77 12 11", false)
	if s := nearSim(r1, r2); s >= 0.8 {
		t.Errorf("results with other numbers alike: %.2f", s)
	}
	if s := nearSim(map[string]struct{}{}, map[string]struct{}{}); s != 1 {
		t.Errorf("empty: %.2f", s)
	}
}

// replayed is what a run of calls through withNearLoop came to.
type replayed struct {
	notes   []int // call indexes whose result carried the note
	refused []int // call indexes not run
}

func replayNear(t *testing.T, h *Harness, calls [][3]string) replayed {
	t.Helper()
	var r replayed
	for i, c := range calls {
		ran := false
		inner := func(_ context.Context, _ llm.ToolCall) (llm.ToolResult, error) {
			ran = true
			return llm.TextResult(c[2]), nil
		}
		out, err := withNearLoop(inner, h)(context.Background(), call(c[0], c[1]))
		if err != nil {
			t.Fatalf("call %d: %v", i, err)
		}
		if !ran {
			r.refused = append(r.refused, i)
			if !strings.HasPrefix(out.Text, "ERROR: this call was NOT run") {
				t.Fatalf("call %d not run without a refusal: %q", i, out.Text)
			}
		}
		if strings.Contains(out.Text, "[loop] Your last") {
			r.notes = append(r.notes, i)
		}
	}
	return r
}

// fixtureCalls is a fold fixture's calls with their results, in order.
func fixtureCalls(t *testing.T, path string) [][3]string {
	t.Helper()
	f, err := foldfix.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	byID := map[string]string{}
	for _, e := range f.Entries {
		if e.Kind == "tool_result" {
			byID[e.ToolCallID] = e.Content
		}
	}
	var out [][3]string
	for _, e := range f.Entries {
		if e.Kind == "tool_call" {
			if res, ok := byID[e.ToolCallID]; ok {
				out = append(out, [3]string{e.ToolName, e.Content, res})
			}
		}
	}
	return out
}

// The measured loop (polyglot-c-py, 2026-12-05). Fold 1 holds the run from
// its first call: about 160 calls of real debugging (a new test each time,
// results that move), then the d146.c, d147.c… near-copies to the fold. Fold
// 2 holds the pgA.c … pgAZ.c run after it. The note must not come in the
// debugging, must come early in each loop, and near-copies must end up not
// run.
func TestNearLoop_PolyglotTrial(t *testing.T) {
	parallel(t)
	h := newNoteHarness(t)
	one := fixtureCalls(t, "testdata/foldfix/polyglot-c-py-fold1-nearloop.json.gz")
	r := replayNear(t, h, one)
	t.Logf("fold 1: %d calls, notes at %v, %d refused (first %v)", len(one), r.notes, len(r.refused), first(r.refused))
	if len(r.notes) == 0 || r.notes[0] < 150 {
		t.Errorf("fold 1: first note at %v; want one, after the debugging (call 150 on)", r.notes)
	}
	if len(r.refused) == 0 {
		t.Errorf("fold 1: no near-copy refused in an 80-call loop")
	}
	if len(r.refused) > 0 && r.refused[0] < r.notes[0] {
		t.Errorf("fold 1: refused at %d before the first note at %d", r.refused[0], r.notes[0])
	}

	h = newNoteHarness(t)
	two := fixtureCalls(t, "testdata/foldfix/polyglot-c-py-fold2-nearloop.json.gz")
	r = replayNear(t, h, two)
	t.Logf("fold 2: %d calls, notes at %v, %d refused (first %v)", len(two), r.notes, len(r.refused), first(r.refused))
	if len(r.notes) == 0 {
		t.Errorf("fold 2: no note in the pgA.c… loop")
	}
}

func first(xs []int) any {
	if len(xs) == 0 {
		return nil
	}
	return xs[0]
}

// A poll whose output moves is progress, however alike the commands.
func TestNearLoop_PollWithMovingOutputIsLeftAlone(t *testing.T) {
	parallel(t)
	h := newNoteHarness(t)
	var calls [][3]string
	for i := 0; i < 40; i++ {
		calls = append(calls, [3]string{"exec",
			fmt.Sprintf(`{"command":"sleep 5; tail -3 /tmp/build.log # %d"}`, i),
			fmt.Sprintf("[%d/400] Building CXX object src/CMakeFiles/core.dir/file_%d.cpp.o\nlinking unit_%d\nwarnings %d", i*9, i*7, i*3, i*2)})
	}
	if r := replayNear(t, h, calls); len(r.notes)+len(r.refused) > 0 {
		t.Errorf("moving poll: notes %v refused %v", r.notes, r.refused)
	}
}

// A sweep whose scores change is a search, not a loop (corewars, the stale
// build: one warrior against five others, a parameter changed each time).
func TestNearLoop_SweepWithChangingScoresIsLeftAlone(t *testing.T) {
	parallel(t)
	h := newNoteHarness(t)
	var calls [][3]string
	for i := 0; i < 30; i++ {
		calls = append(calls, [3]string{"exec",
			fmt.Sprintf(`{"command":"pmars -b -r 100 -f cand/v1.red warriors/stone.red -D STEP=%d"}`, 2700+i*13),
			fmt.Sprintf("V1 vs stone: Results: %d %d %d", 40+i, 50-i, 10+i%3)})
	}
	if r := replayNear(t, h, calls); len(r.notes)+len(r.refused) > 0 {
		t.Errorf("sweep: notes %v refused %v", r.notes, r.refused)
	}
}

// Rewriting one file with different code, "done" back each time: a tiny
// result is compared only when the arguments are nearly byte-alike.
func TestNearLoop_EditsWithATinyResultAreLeftAlone(t *testing.T) {
	parallel(t)
	h := newNoteHarness(t)
	body := strings.Repeat(";redcode-94\n;name ClassicScout\n;assert CORESIZE==8000\n       org next\n", 3)
	var calls [][3]string
	for i := 0; i < 20; i++ {
		calls = append(calls, [3]string{"exec",
			fmt.Sprintf(`{"command":"cat > lib/scout.red <<'EOF'\n%sCOUNT EQU %d\nscan%c add #%d, ptr\nEOF\necho done"}`, body, i, 'a'+i, 7*i),
			"done"})
	}
	if r := replayNear(t, h, calls); len(r.notes)+len(r.refused) > 0 {
		t.Errorf("edits: notes %v refused %v", r.notes, r.refused)
	}
}

// The escalation: the note at calls, again at 2×calls, refusals from
// 3×calls; a call that is not a near-copy runs, and ends the run.
func TestNearLoop_Escalates(t *testing.T) {
	parallel(t)
	h := newNoteHarness(t)
	var calls [][3]string
	for i := 0; i < 3*defaultNearLoopCalls+3; i++ {
		calls = append(calls, [3]string{"exec",
			fmt.Sprintf(`{"command":"cd /tmp/t && cat > pg%c.c <<'EOF'\n#if 0\nx\n#endif\nint main(void){return 0;}\nEOF\ngcc pg%c.c"}`, 'A'+i, 'A'+i),
			"pgX.c:9:1: error: unknown type name 'import'\n    9 | import sys\n      | ^~~~~~\nc-rc=1"})
	}
	calls = append(calls, [3]string{"read", `{"path":"/app/polyglot/main.py.c"}`, "1\t#if 0\n2\t\"\"\"\n3\t#endif"})
	r := replayNear(t, h, calls)
	n := defaultNearLoopCalls
	if len(r.notes) != 2 || r.notes[0] != n || r.notes[1] != 2*n {
		t.Errorf("notes at %v, want [%d %d]", r.notes, n, 2*n)
	}
	if len(r.refused) == 0 || r.refused[0] != 3*n+1 {
		t.Errorf("refused %v, want from %d", r.refused, 3*n+1)
	}
	if last := len(calls) - 1; len(r.refused) > 0 && r.refused[len(r.refused)-1] == last {
		t.Errorf("the different call was refused")
	}
	if h.near.run != 0 {
		t.Errorf("run after a different call: %d", h.near.run)
	}
}

// DUN_NEAR_LOOP=0 turns it off.
func TestNearLoop_Off(t *testing.T) {
	t.Setenv("DUN_NEAR_LOOP", "0")
	h := newNoteHarness(t)
	var calls [][3]string
	for i := 0; i < 30; i++ {
		calls = append(calls, [3]string{"exec", fmt.Sprintf(`{"command":"gcc d%d.c"}`, i), "d.c:1: error: unknown type name 'import' here"})
	}
	if r := replayNear(t, h, calls); len(r.notes)+len(r.refused) > 0 {
		t.Errorf("off: notes %v refused %v", r.notes, r.refused)
	}
}
