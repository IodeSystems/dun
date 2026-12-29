package dund

import (
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/iodesystems/dun/proto"
	"github.com/iodesystems/std/testwait"
)

// discussCap sets agents.discussions for a test.
func discussCap(t *testing.T, n int) {
	t.Helper()
	old := discussionsMax
	discussionsMax = func() int { return n }
	t.Cleanup(func() { discussionsMax = old })
}

// subjectSpawn is from's spawn of the child keyed subject, as its engine
// asks dund; the answer's error is the test's to check.
func subjectSpawnReq(svc *Service, from *session, req proto.PlanSpawnReq) proto.PeerReply {
	if req.Folder == "" {
		req.Folder = from.workspace
	}
	return svc.peerOp(from, nil, proto.PeerRequest{Op: "plan_spawn", Spawn: &req})
}

// recOf is id's start record: its subject and its end.
func recOf(t *testing.T, svc *Service, id string) childRec {
	t.Helper()
	ses, err := svc.Get(alice, id)
	if err != nil {
		t.Fatal(err)
	}
	ses.actMu.Lock()
	defer ses.actMu.Unlock()
	if ses.child == nil {
		t.Fatalf("%s has no start record", id)
	}
	return *ses.child
}

// An artifact chat is a spawned session: SpawnedBy its spawner, its
// subject "artifact:<file>", its brief its first message. Its turn's end
// reaches the spawner by the one message verb. A second chat with the
// same file is the first (Started false); Find starts none.
func TestSubject_ArtifactChatIsASpawnedSession(t *testing.T) {
	briefCaps(t, 16, 4)
	svc, sp, root := planSvc(t)
	subj := proto.ArtifactSubject + "/w/doc.md"
	rep := subjectSpawnReq(svc, root, proto.PlanSpawnReq{Brief: "about doc.md", Subject: subj})
	if rep.Error != "" || !rep.Started {
		t.Fatalf("spawn: %+v", rep)
	}
	if _, _, shaped := proto.ParseChildSession(rep.ID); shaped {
		t.Fatalf("id %q is <parent>.<n>", rep.ID)
	}
	if sum := summaryOf(t, svc, rep.ID); sum.SpawnedBy != root.id {
		t.Fatalf("summary: %+v", sum)
	}
	if r := recOf(t, svc, rep.ID); r.Subject != subj || r.discussion() {
		t.Fatalf("record: %+v", r)
	}
	testwait.Until(t, "its brief", 0, func() bool { return briefStarted(sp, rep.ID, "about doc.md") })
	got := waitRecord(t, sp, "peer "+root.id+": ")
	if !strings.HasSuffix(got, rep.Name+" finished: re: about doc.md") {
		t.Fatalf("the report: %q", got)
	}
	again := subjectSpawnReq(svc, root, proto.PlanSpawnReq{Brief: "about doc.md again", Subject: subj})
	if again.Error != "" || again.Started || again.ID != rep.ID {
		t.Fatalf("second chat: %+v, want %s found", again, rep.ID)
	}
	if f := subjectSpawnReq(svc, root, proto.PlanSpawnReq{Subject: proto.ArtifactSubject + "/w/other.md", Find: true}); f.Error != "" || f.ID != "" {
		t.Fatalf("find of none: %+v", f)
	}
}

// An artifact chat is in the queue, against agents.max: at the cap it is
// refused, since it would not start now.
func TestSubject_ArtifactChatRefusedAtAgentsMax(t *testing.T) {
	briefCaps(t, 16, 1)
	svc, sp, root := planSvc(t)
	r := spawnBrief(t, svc, root, proto.PlanSpawnReq{Brief: "slow"})
	testwait.Until(t, "a child's start", 0, func() bool { return briefStarted(sp, r.ID, "slow") })
	rep := subjectSpawnReq(svc, root, proto.PlanSpawnReq{Brief: "about doc.md", Subject: proto.ArtifactSubject + "/w/doc.md"})
	if !strings.Contains(rep.Error, "1 children running (agents.max 1)") {
		t.Fatalf("at the cap: %+v", rep)
	}
}

// Three discussions, each a spawned session: its brief its system prompt
// (--brief-file), the person's say its first message. Its turns are the
// person's: a turn's end reports nothing to its spawner. Its spawner ends
// it with a message; the reply to that is its one report, then its engine
// stops. A discussion's change to its item goes to its spawner's engine
// (subject-edit) and back.
func TestSubject_ThreeDiscussionsTakeTurns(t *testing.T) {
	briefCaps(t, 16, 4)
	discussCap(t, 4)
	svc, sp, root := planSvc(t)
	var ids []string
	for _, step := range []string{"1", "2", "3"} {
		rep := subjectSpawnReq(svc, root, proto.PlanSpawnReq{Brief: "discuss step " + step, Subject: step, Say: "why " + step + "?"})
		if rep.Error != "" || !rep.Started {
			t.Fatalf("discussion %s: %+v", step, rep)
		}
		ids = append(ids, rep.ID)
		r := recOf(t, svc, rep.ID)
		if !r.discussion() || r.Subject != step || r.BriefFile == "" {
			t.Fatalf("record: %+v", r)
		}
		if b, err := os.ReadFile(r.BriefFile); err != nil || string(b) != "discuss step "+step {
			t.Fatalf("brief file: %q %v", b, err)
		}
		testwait.Until(t, "its first message", 0, func() bool { return briefStarted(sp, rep.ID, "why "+step+"?") })
		var args []string
		for _, a := range sp.spawnArgs() {
			if i := slices.Index(a, "--resume"); i >= 0 && a[i+1] == rep.ID {
				args = a
			}
		}
		if i := slices.Index(args, "--subject"); i < 0 || args[i+1] != root.id+"#"+step {
			t.Fatalf("start args %q: no --subject", args)
		}
	}
	// The person's next turn in the second: still no report.
	if err := svc.Send(alice, ids[1], proto.NewCommand("", &proto.User{Content: "and then?"})); err != nil {
		t.Fatal(err)
	}
	waitRecord(t, sp, "user "+ids[1]+": and then?")
	// An edit from the first, made by its spawner's engine.
	d1, _ := svc.Get(alice, ids[0])
	params, _ := json.Marshal(map[string]string{"what": "new text"})
	ed := svc.peerOp(d1, nil, proto.PeerRequest{Op: "subject_edit", Subject: &proto.SubjectReq{Kind: "revise", Params: params}})
	if ed.Error != "" || !strings.HasPrefix(ed.Sent, "revise by ") || !strings.HasSuffix(ed.Sent, " on 1") {
		t.Fatalf("edit: %+v", ed)
	}
	if c := waitRecord(t, sp, "control "+root.id+": subject-edit"); !strings.Contains(c, `"child":"`+ids[0]+`"`) {
		t.Fatalf("control: %q", c)
	}
	for _, r := range sp.received() {
		if strings.HasPrefix(r, "peer "+root.id+": ") {
			t.Fatalf("a discussion's turn reported: %q", r)
		}
	}
	// The spawner ends the third with a message: its reply is the report.
	if rep := svc.peerOp(root, nil, proto.PeerRequest{Op: "subject_end", Subject: &proto.SubjectReq{Key: "3", Text: "answered: go"}}); rep.Error != "" {
		t.Fatalf("end: %+v", rep)
	}
	waitRecord(t, sp, "peer "+ids[2]+": from ")
	// The fake engine runs no turn on a message; the real one does. Its
	// next turn's end is the report.
	if err := svc.Send(alice, ids[2], proto.NewCommand("", &proto.User{Content: "my report"})); err != nil {
		t.Fatal(err)
	}
	got := waitRecord(t, sp, "peer "+root.id+": ")
	if !strings.HasSuffix(got, " finished: re: my report") {
		t.Fatalf("the report: %q", got)
	}
	testwait.Until(t, "the third's end", 0, func() bool { return recOf(t, svc, ids[2]).Ended })
	ses3, _ := svc.Get(alice, ids[2])
	testwait.Until(t, "the third's engine stopped", 0, func() bool { return !ses3.loaded() })
	// A closed one (no message) ends quietly; its key starts a new one next.
	if rep := svc.peerOp(root, nil, proto.PeerRequest{Op: "subject_end", Subject: &proto.SubjectReq{Key: "2"}}); rep.Error != "" {
		t.Fatalf("close: %+v", rep)
	}
	if !recOf(t, svc, ids[1]).Ended {
		t.Fatal("the second is not ended")
	}
	again := subjectSpawnReq(svc, root, proto.PlanSpawnReq{Brief: "discuss step 2", Subject: "2", Say: "back again"})
	if again.Error != "" || !again.Started || again.ID == ids[1] {
		t.Fatalf("a new discussion of 2: %+v", again)
	}
}

// A discussion counts against agents.discussions (4), not agents.max: with
// agents.max 1 used by a brief's child, four discussions start; a fifth is
// refused, naming the cap.
func TestSubject_DiscussionCapNotAgentsMax(t *testing.T) {
	briefCaps(t, 16, 1)
	discussCap(t, 4)
	svc, sp, root := planSvc(t)
	b := spawnBrief(t, svc, root, proto.PlanSpawnReq{Brief: "slow"})
	testwait.Until(t, "the brief's child", 0, func() bool { return briefStarted(sp, b.ID, "slow") })
	for _, step := range []string{"1", "2", "3", "4"} {
		rep := subjectSpawnReq(svc, root, proto.PlanSpawnReq{Brief: "d", Subject: step, Say: "q " + step})
		if rep.Error != "" || !rep.Started {
			t.Fatalf("discussion %s: %+v", step, rep)
		}
		testwait.Until(t, "its first message", 0, func() bool { return briefStarted(sp, rep.ID, "q "+step) })
	}
	if rep := subjectSpawnReq(svc, root, proto.PlanSpawnReq{Brief: "d", Subject: "5", Say: "q 5"}); !strings.Contains(rep.Error, "4 discussions open (agents.discussions 4)") {
		t.Fatalf("the fifth: %+v", rep)
	}
	// Ending one frees its place.
	if rep := svc.peerOp(root, nil, proto.PeerRequest{Op: "subject_end", Subject: &proto.SubjectReq{Key: "1"}}); rep.Error != "" {
		t.Fatal(rep.Error)
	}
	if rep := subjectSpawnReq(svc, root, proto.PlanSpawnReq{Brief: "d", Subject: "5", Say: "q 5"}); rep.Error != "" {
		t.Fatalf("the fifth after one ended: %+v", rep)
	}
}

// Archive cascades to a session's discussions and artifact chats: they are
// sessions under it by SpawnedBy.
func TestSubject_ForgetCascades(t *testing.T) {
	briefCaps(t, 16, 4)
	discussCap(t, 4)
	svc, sp, root := planSvc(t)
	d := subjectSpawnReq(svc, root, proto.PlanSpawnReq{Brief: "d", Subject: "1", Say: "why?"})
	a := subjectSpawnReq(svc, root, proto.PlanSpawnReq{Brief: "about doc.md", Subject: proto.ArtifactSubject + "/w/doc.md"})
	for _, r := range []proto.PeerReply{d, a} {
		if r.Error != "" {
			t.Fatal(r.Error)
		}
	}
	testwait.Until(t, "the discussion's start", 0, func() bool { return briefStarted(sp, d.ID, "why?") })
	got, err := svc.Descendants(alice, root.id)
	if err != nil || len(got) != 2 || !slices.Contains(got, d.ID) || !slices.Contains(got, a.ID) {
		t.Fatalf("descendants %v (%v)", got, err)
	}
	if err := svc.Forget(alice, root.id); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{d.ID, a.ID} {
		if _, err := svc.Get(alice, id); err == nil {
			t.Errorf("%s is still there", id)
		}
	}
}

// No code path makes a <parent>.<n> id: every child spawned (a brief's, a
// step's, a discussion, an artifact chat) has an opaque id of its own, and
// dund's registry, after all of them, has no S.n row.
func TestSubject_NoChildIDIsMinted(t *testing.T) {
	briefCaps(t, 16, 4)
	discussCap(t, 4)
	svc, _, root := planSvc(t)
	reps := []proto.PeerReply{
		spawnBrief(t, svc, root, proto.PlanSpawnReq{Brief: "b"}),
		subjectSpawnReq(svc, root, proto.PlanSpawnReq{Brief: "d", Subject: "1", Say: "q"}),
		subjectSpawnReq(svc, root, proto.PlanSpawnReq{Brief: "y", Subject: "yours:abc", Say: "q"}),
		subjectSpawnReq(svc, root, proto.PlanSpawnReq{Brief: "a", Subject: proto.ArtifactSubject + "/w/doc.md"}),
	}
	for _, r := range reps {
		if r.Error != "" {
			t.Fatal(r.Error)
		}
		if _, _, shaped := proto.ParseChildSession(r.ID); shaped {
			t.Fatalf("minted %q", r.ID)
		}
	}
	for _, sum := range svc.List(alice) {
		if _, _, shaped := proto.ParseChildSession(sum.ID); shaped {
			t.Fatalf("an S.n row: %+v", sum)
		}
	}
}
