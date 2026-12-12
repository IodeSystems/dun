package acpgw

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image/color"
	"strconv"
	"strings"
	"time"
)

// toolrunAnswer carries the answer to fakeToolrun's permission question
// (request id 101) from the fake's read loop to its turn.
var toolrunAnswer = make(chan string, 1)

// fakeToolrun answers "toolrun N [MS]" (the desk's e2e of tool call
// groups): a thought, then N tool calls in a row, cycling read, edit, run
// and search, each in progress for about MS milliseconds (default 300; a
// run's output arrives a line at a time), with one that fails (a third of
// the way), a thought between calls (half way), one with two images (two
// thirds), and an edit near the end that asks permission first and waits
// for the answer; then "toolrun done" and the turn's end.
func fakeToolrun(send func(map[string]any), id json.RawMessage, sid, args string) {
	f := strings.Fields(args)
	n := 0
	if len(f) > 0 {
		n, _ = strconv.Atoi(f[0])
	}
	ms := 300
	if len(f) > 1 {
		ms, _ = strconv.Atoi(f[1])
	}
	up := func(u map[string]any) {
		send(map[string]any{"method": "session/update", "params": map[string]any{"sessionId": sid, "update": u}})
	}
	text := func(t string) []any {
		return []any{map[string]any{"type": "content", "content": map[string]any{"type": "text", "text": t}}}
	}
	nap := func(part int) { time.Sleep(time.Duration(ms/part) * time.Millisecond) }
	b64 := base64.StdEncoding.EncodeToString
	go func() {
		up(map[string]any{"sessionUpdate": "agent_thought_chunk", "content": map[string]any{"type": "text", "text": "Looking around the repository first."}})
		for i := 0; i < n; i++ {
			cid := fmt.Sprintf("tr-%d", i)
			switch {
			case i == n/3: // a failure
				up(map[string]any{"sessionUpdate": "tool_call", "toolCallId": cid, "title": "Run the linter", "kind": "execute", "status": "in_progress",
					"rawInput": map[string]any{"command": "golangci-lint run ./..."}})
				nap(1)
				up(map[string]any{"sessionUpdate": "tool_call_update", "toolCallId": cid, "status": "failed",
					"content": text("internal/a/a.go:12:2: ineffectual assignment to err (ineffassign)\ninternal/b/b.go:40:1: exported func B should have comment\nexit status 1\n")})
				continue
			case i == 2*n/3: // images
				up(map[string]any{"sessionUpdate": "tool_call", "toolCallId": cid, "title": "browser_screenshot", "kind": "other", "status": "in_progress"})
				nap(1)
				up(map[string]any{"sessionUpdate": "tool_call_update", "toolCallId": cid, "status": "completed", "content": []any{
					map[string]any{"type": "content", "content": map[string]any{"type": "image", "mimeType": "image/png", "data": b64(pic(320, 200, color.RGBA{220, 255, 0, 255}))}},
					map[string]any{"type": "content", "content": map[string]any{"type": "image", "mimeType": "image/png", "data": b64(pic(320, 200, color.RGBA{40, 255, 0, 255}))}},
				}})
				continue
			case i == n-3 && n >= 6: // waits on permission
				diff := map[string]any{"type": "diff", "path": "src/config.go", "oldText": "const Port = 80\n", "newText": "// Port is where it listens.\nconst Port = 8080\n"}
				up(map[string]any{"sessionUpdate": "tool_call", "toolCallId": cid, "title": "Edit src/config.go", "kind": "edit", "status": "pending", "content": []any{diff}})
				send(map[string]any{"id": 101, "method": "session/request_permission", "params": map[string]any{"sessionId": sid,
					"toolCall": map[string]any{"toolCallId": cid, "title": "Edit src/config.go", "kind": "edit", "content": []any{diff}},
					"options":  []any{map[string]any{"optionId": "reject", "name": "Reject", "kind": "reject_once"}, map[string]any{"optionId": "allow", "name": "Allow", "kind": "allow_once"}}}})
				st := "completed"
				if <-toolrunAnswer != "allow" {
					st = "failed"
				}
				up(map[string]any{"sessionUpdate": "tool_call_update", "toolCallId": cid, "status": st})
				continue
			case i == n/2:
				up(map[string]any{"sessionUpdate": "agent_thought_chunk", "content": map[string]any{"type": "text", "text": "The tests pass so far; next, the config."}})
			}
			switch i % 4 {
			case 0:
				up(map[string]any{"sessionUpdate": "tool_call", "toolCallId": cid, "title": fmt.Sprintf("Read pkg/f%d.go", i), "kind": "read", "status": "in_progress",
					"locations": []any{map[string]any{"path": fmt.Sprintf("pkg/f%d.go", i)}}})
				nap(1)
				up(map[string]any{"sessionUpdate": "tool_call_update", "toolCallId": cid, "status": "completed", "content": text(fmt.Sprintf("package f\n\n// F%d is one.\nfunc F%d() int { return %d }\n", i, i, i))})
			case 1:
				up(map[string]any{"sessionUpdate": "tool_call", "toolCallId": cid, "title": fmt.Sprintf("Edit pkg/f%d.go", i), "kind": "edit", "status": "in_progress"})
				nap(1)
				up(map[string]any{"sessionUpdate": "tool_call_update", "toolCallId": cid, "status": "completed", "content": []any{map[string]any{"type": "diff", "path": fmt.Sprintf("pkg/f%d.go", i),
					"oldText": "package f\n\nconst N = 1\n", "newText": fmt.Sprintf("package f\n\n// N is %d.\nconst N = %d\nconst M = N + 1\n", i, i)}}})
			case 2:
				up(map[string]any{"sessionUpdate": "tool_call", "toolCallId": cid, "title": "Run the tests", "kind": "execute", "status": "in_progress",
					"rawInput": map[string]any{"command": fmt.Sprintf("go test ./pkg/%d/...", i)}})
				out := ""
				for j := 0; j < 4; j++ {
					nap(4)
					out += fmt.Sprintf("ok  \tpkg/%d/sub%d\t0.0%ds\n", i, j, j)
					up(map[string]any{"sessionUpdate": "tool_call_update", "toolCallId": cid, "content": text(out)})
				}
				up(map[string]any{"sessionUpdate": "tool_call_update", "toolCallId": cid, "status": "completed"})
			case 3:
				up(map[string]any{"sessionUpdate": "tool_call", "toolCallId": cid, "title": fmt.Sprintf("Search for F%d", i), "kind": "search", "status": "in_progress",
					"rawInput": map[string]any{"pattern": fmt.Sprintf("F%d", i)}})
				nap(1)
				up(map[string]any{"sessionUpdate": "tool_call_update", "toolCallId": cid, "status": "completed", "content": text(fmt.Sprintf("pkg/f%d.go:3\npkg/use.go:%d\n", i, i))})
			}
		}
		up(map[string]any{"sessionUpdate": "agent_message_chunk", "content": map[string]any{"type": "text", "text": "toolrun done"}})
		send(map[string]any{"id": id, "result": map[string]any{"stopReason": "end_turn"}})
	}()
}

// fakeThinkrun answers "thinkrun N [MS] [W]" (the desk's e2e of a turn
// that must not bounce): a thought streamed a few words at a time (W more
// words of it, default none, for a long one), titled as dun's prompt asks
// (a bold line, then a plain # heading for each step), then N tool
// calls in a row (read, run, search; a run's output arrives a line at a
// time and is long every fifth call), a streamed thought after every
// fourth call, each step about MS milliseconds (default 150); then a
// last thought, "thinkrun done" and the turn's end. No question is asked.
func fakeThinkrun(send func(map[string]any), id json.RawMessage, sid, args string) {
	f := strings.Fields(args)
	n := 0
	if len(f) > 0 {
		n, _ = strconv.Atoi(f[0])
	}
	ms := 150
	if len(f) > 1 {
		ms, _ = strconv.Atoi(f[1])
	}
	up := func(u map[string]any) {
		send(map[string]any{"method": "session/update", "params": map[string]any{"sessionId": sid, "update": u}})
	}
	text := func(t string) []any {
		return []any{map[string]any{"type": "content", "content": map[string]any{"type": "text", "text": t}}}
	}
	nap := func(part int) { time.Sleep(time.Duration(ms/part) * time.Millisecond) }
	extra := 0
	if len(f) > 2 {
		extra, _ = strconv.Atoi(f[2])
	}
	every := 0 // every F-th call fails (0: none)
	if len(f) > 3 {
		every, _ = strconv.Atoi(f[3])
	}
	think := func(t string) {
		ws := strings.SplitAfter(t, " ")
		step := max(1, len(ws)/80) // a long thought in about 80 chunks
		for i := 0; i < len(ws); i += step {
			up(map[string]any{"sessionUpdate": "agent_thought_chunk", "content": map[string]any{"type": "text", "text": strings.Join(ws[i:min(i+step, len(ws))], "")}})
			nap(8)
		}
	}
	go func() {
		long := ""
		for i := 0; i < extra; i += 12 {
			if i%240 == 0 {
				long += fmt.Sprintf("\n\n# Step %d of the survey\n\n", i/240+1)
			}
			long += "the callers of this package read its config once and keep it, so a change here is safe. "
		}
		think("**Looking around the repository**\n\nThe package layout is the usual one: cmd for the binaries, internal for the rest, and the tests beside the code they test. I will read the files the change touches, run their tests, then search for the callers." + long)
		for i := 0; i < n; i++ {
			cid := fmt.Sprintf("th-%d", i)
			// A failing call: a run's command exits 1 (its status still
			// completed, its rawOutput says the exit), the others fail.
			failing := every > 0 && i%every == every-1
			done := func(content []any) map[string]any {
				u := map[string]any{"sessionUpdate": "tool_call_update", "toolCallId": cid, "status": "completed"}
				if content != nil {
					u["content"] = content
				}
				if failing {
					u["status"] = "failed"
					u["content"] = text(fmt.Sprintf("error: call %d failed\nsee the log for more\n", i))
				}
				return u
			}
			switch i % 3 {
			case 0:
				up(map[string]any{"sessionUpdate": "tool_call", "toolCallId": cid, "title": fmt.Sprintf("Read pkg/f%d.go", i), "kind": "read", "status": "in_progress"})
				nap(1)
				up(done(text(fmt.Sprintf("package f\n\nfunc F%d() int { return %d }\n", i, i))))
			case 1:
				up(map[string]any{"sessionUpdate": "tool_call", "toolCallId": cid, "title": "Run the tests", "kind": "execute", "status": "in_progress",
					"rawInput": map[string]any{"command": fmt.Sprintf("go test ./pkg/%d/...", i)}})
				lines := 4
				if i%5 == 1 {
					lines = 60
				}
				out := ""
				for j := 0; j < lines; j++ {
					if j%(lines/4) == 0 {
						nap(4)
					}
					out += fmt.Sprintf("ok  \tpkg/%d/sub%d\t0.0%ds\n", i, j, j%10)
					up(map[string]any{"sessionUpdate": "tool_call_update", "toolCallId": cid, "content": text(out)})
				}
				if failing {
					out += fmt.Sprintf("--- FAIL: TestF%d (0.00s)\nFAIL\tpkg/%d\n", i, i)
					up(map[string]any{"sessionUpdate": "tool_call_update", "toolCallId": cid, "status": "completed", "content": text(out), "rawOutput": map[string]any{"exitCode": 1}})
				} else {
					up(map[string]any{"sessionUpdate": "tool_call_update", "toolCallId": cid, "status": "completed"})
				}
			case 2:
				up(map[string]any{"sessionUpdate": "tool_call", "toolCallId": cid, "title": fmt.Sprintf("Search for F%d", i), "kind": "search", "status": "in_progress",
					"rawInput": map[string]any{"pattern": fmt.Sprintf("F%d", i)}})
				nap(1)
				up(done(text(fmt.Sprintf("pkg/f%d.go:3\npkg/use.go:%d\n", i, i))))
			}
			if i%4 == 3 {
				think(fmt.Sprintf("# Checking the callers of F%d\n\nCall %d done; the callers so far agree with the change, so on to the next file.", i, i))
			}
		}
		think("\n\n# Summary: everything passes\n\nWriting up what changed.")
		up(map[string]any{"sessionUpdate": "agent_message_chunk", "content": map[string]any{"type": "text", "text": "thinkrun done"}})
		send(map[string]any{"id": id, "result": map[string]any{"stopReason": "end_turn"}})
	}()
}
