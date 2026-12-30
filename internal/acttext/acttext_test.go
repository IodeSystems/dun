package acttext

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/iodesystems/dun/proto"
)

func inv() proto.YourAsk {
	return proto.YourAsk{ID: "ya1", Words: "why did refunds double?", Report: "/r/report.md", Findings: []proto.Finding{
		{ID: "f1", Claim: "the job runs twice", Evidence: []string{"crontab.txt"}, Fix: "drop the second line", Measure: "grep -c refund crontab.txt | grep -qx 1"},
		{ID: "f2", Claim: "no test", Evidence: []string{"no test file"}, Fix: "add a test", Measure: "go test ./refund/"},
	}}
}

// The pick reads back as written, each brief under its line, a heading
// inside a brief included; an unticked line and an edited fix are read as
// the person left them.
func TestPick_ReadsItsLinesAndBriefs(t *testing.T) {
	sub := proto.AskSubject{Item: "ya1", Folder: "/w", Acts: proto.ActsPick}
	text := PickText(inv(), sub, map[string]string{"f1": "Read crontab.txt first.\n\n## Done\nOne line left.", "f2": "Write it in refund_test.go."})
	if !strings.Contains(text, SubjectLines(sub)) {
		t.Fatalf("no subject:\n%s", text)
	}
	text = strings.Replace(text, "- [x] f2:", "- [ ] f2:", 1)
	text = strings.Replace(text, "fix: drop the second line", "fix: drop the 2nd line", 1)
	ps := ParsePicks(text)
	if len(ps) != 2 {
		t.Fatalf("%d picks:\n%s", len(ps), text)
	}
	if p := ps[0]; !p.Picked || p.Fix != "drop the 2nd line" || p.Measure != "grep -c refund crontab.txt | grep -qx 1" || p.Brief != "Read crontab.txt first.\n\n## Done\nOne line left." {
		t.Errorf("f1: %+v", p)
	}
	if p := ps[1]; p.Picked || p.Brief != "Write it in refund_test.go." {
		t.Errorf("f2: %+v", p)
	}
	if Picked(ps) != 1 {
		t.Errorf("picked: %d", Picked(ps))
	}
	if task := FixTask(ps[0], inv(), "/w"); !strings.Contains(task, "Done when: drop the 2nd line; `grep -c refund crontab.txt | grep -qx 1` passes") || !strings.Contains(task, "## Done") {
		t.Errorf("the task:\n%s", task)
	}
}

// A lesson's line is the rule line under its folder; a backtick, a file
// outside the folder and a symlink on the path are refused.
func TestLesson_ReadsItsRuleAndRefuses(t *testing.T) {
	dir := t.TempDir()
	f := inv().Findings[0]
	f.Lesson, f.Seen = "dup-cron", &proto.FindingSeen{Item: "ask:ya0", Finding: "f3", Claim: "it ran twice", Fix: "one line"}
	sub := proto.AskSubject{Item: "ya1", Folder: dir}
	text := LessonText(inv(), sub, "AGENTS.md", f)
	file, line, err := ParseLesson(text, dir)
	if err != nil || file != filepath.Join(dir, "AGENTS.md") || !strings.HasPrefix(line, "- dup-cron: drop the second line.") {
		t.Fatalf("parsed: %q %q %v", file, line, err)
	}
	if _, _, err := ParseLesson(strings.Replace(text, line, "- run `rm`", 1), dir); err == nil || !strings.Contains(err.Error(), "backtick") {
		t.Errorf("a backtick: %v", err)
	}
	if _, _, err := ParseLesson(strings.Replace(text, filepath.Join(dir, "AGENTS.md"), "/etc/passwd", 1), dir); err == nil || !strings.Contains(err.Error(), "is not under") {
		t.Errorf("outside: %v", err)
	}
	if err := os.Symlink(t.TempDir(), filepath.Join(dir, "docs")); err != nil {
		t.Fatal(err)
	}
	if _, _, err := ParseLesson(strings.Replace(text, filepath.Join(dir, "AGENTS.md"), filepath.Join(dir, "docs", "nudges.md"), 1), dir); err == nil || !strings.Contains(err.Error(), "symlink") {
		t.Errorf("a link: %v", err)
	}
	if LessonKey(LessonArtifact("dup-cron")) != "dup-cron" || LessonKey("pick.md") != "" {
		t.Error("the key of an artifact's name")
	}
}

// The intake list reads back as written: a new line's brief under it, a
// numbered list inside the brief not a line of the list.
func TestIntake_ReadsItsLinesAndBriefs(t *testing.T) {
	sub := proto.AskSubject{Item: "ya2", Folder: "/w", Acts: proto.ActsIntake}
	lines := []Line{
		{Kind: proto.ActNew, Target: "/w/refund", Title: "a refund test", DoneWhen: "go test passes", Owner: "s1", Brief: "Steps:\n1. read\n2. write"},
		{Kind: proto.ActExtend, Target: "ask:ya3", Title: "ship it", DoneWhen: "deployed", Owner: "s2"},
	}
	text := IntakeText(sub, "sync", lines, "the notes", "s1")
	got := ParseIntakeFile(text)
	if len(got) != 2 || got[0].Brief != "Steps:\n1. read\n2. write" || got[0].Title != "a refund test" || got[1].Kind != proto.ActExtend || got[1].Brief != "" {
		t.Fatalf("parsed %+v from:\n%s", got, text)
	}
}

// A pick that lists a finding twice is refused, named.
func TestPick_AFindingTwiceIsRefused(t *testing.T) {
	ps := ParsePicks("- [x] f1: a | fix: b | measure: `true`\n- [ ] F1: a | fix: c | measure: `true`\n")
	if err := CheckPicks(ps); err == nil || err.Error() != "f1 is listed twice" {
		t.Fatalf("%v", err)
	}
	if err := CheckPicks(ps[:1]); err != nil {
		t.Fatal(err)
	}
}
