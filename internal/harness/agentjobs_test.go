package harness

import (
	"sync"
	"testing"
	"time"
)

// A child's background jobs reach the parent's OnAgentJobs, marked with
// the child and the step it works: the desk shows them beside the
// session's own (docs/acp.md "Background jobs"). Its start and its end
// each push every child's list.
func TestAgentJobs_ChildJobsReachTheParent(t *testing.T) {
	parallel(t)
	parent := testHarness(t)
	var mu sync.Mutex
	var last []JobInfo
	parent.cfg.OnAgentJobs = func(js []JobInfo) {
		mu.Lock()
		last = js
		mu.Unlock()
	}
	child := testHarness(t)
	sa := &subAgent{num: 3, step: "2.1", parent: parent, h: child}
	parent.agMu.Lock()
	parent.agents = map[int]*subAgent{3: sa}
	parent.agMu.Unlock()
	sa.hook(child)

	child.newJobStarted(HostExec{Dir: t.TempDir()}, "echo child-bg; exit 1")
	got := func() []JobInfo {
		mu.Lock()
		defer mu.Unlock()
		return last
	}
	if js := got(); len(js) != 1 || js[0].State != "running" || js[0].Agent != 3 || js[0].Step != "2.1" {
		t.Fatalf("the start: want one running job of child 3 on step 2.1, got %+v", js)
	}
	waitFor(t, 10*time.Second, func() bool {
		js := got()
		return len(js) == 1 && js[0].State != "running"
	})
	if j := got()[0]; j.State != "failed" || j.Code != 1 || j.Agent != 3 || j.Command != "echo child-bg; exit 1" {
		t.Errorf("the end: %+v", j)
	}
	if own := parent.Jobs(); len(own) != 0 {
		t.Errorf("a child's job is not the parent's own: %+v", own)
	}
	if all := parent.AgentJobs(); len(all) != 1 || all[0].Agent != 3 {
		t.Errorf("AgentJobs: %+v", all)
	}

	// A stopped child keeps its ended jobs; one it last said runs is gone
	// with its shell.
	sa.jobsMu.Lock()
	sa.jobs = append(sa.jobs, JobInfo{ID: 2, State: "running", Agent: 3})
	sa.jobsMu.Unlock()
	if all := parent.AgentJobs(); len(all) != 2 {
		t.Fatalf("a live child's jobs: %+v", all)
	}
	sa.mu.Lock()
	sa.h = nil
	sa.mu.Unlock()
	if all := parent.AgentJobs(); len(all) != 1 || all[0].ID != 1 {
		t.Errorf("a stopped child's jobs: %+v", all)
	}
}

// A hosted child's jobs go to its own session and to the parent's
// AgentJobs: the child's OnJobs (as Wire sets it) is chained by hook
// before the parent's aggregate is pushed, with the list unmarked for
// the child and marked for the parent. The parent's own Jobs never see
// a child's job.
func TestChildHost_JobsOnChildSessionAndParentAgentJobs(t *testing.T) {
	parallel(t)
	parent := testHarness(t)
	var mu sync.Mutex
	var ownParent []JobInfo
	parent.cfg.OnJobs = func(js []JobInfo) {
		mu.Lock()
		ownParent = js
		mu.Unlock()
	}
	var parentJobs []JobInfo
	parent.cfg.OnAgentJobs = func(js []JobInfo) {
		mu.Lock()
		parentJobs = js
		mu.Unlock()
	}
	child := testHarness(t)
	var childJobs []JobInfo
	// Wire's effect: the child's own session's callback, set before hook.
	child.cfg.OnJobs = func(js []JobInfo) {
		mu.Lock()
		childJobs = js
		mu.Unlock()
	}
	sa := &subAgent{num: 3, step: "2.1", parent: parent, h: child}
	parent.agMu.Lock()
	parent.agents = map[int]*subAgent{3: sa}
	parent.agMu.Unlock()
	sa.hook(child)

	if childJobs != nil || parentJobs != nil || ownParent != nil {
		t.Fatalf("before any job: child %v parentAgentJobs %v parentOwn %v", childJobs, parentJobs, ownParent)
	}
	child.newJobStarted(HostExec{Dir: t.TempDir()}, "echo child-bg; exit 1")
	got := func() (child, agent, own []JobInfo) {
		mu.Lock()
		defer mu.Unlock()
		return childJobs, parentJobs, ownParent
	}
	if cj, aj, own := got(); len(cj) != 1 || cj[0].State != "running" || cj[0].Agent != 0 || cj[0].Step != "" || cj[0].Command != "echo child-bg; exit 1" {
		t.Fatalf("the child's session on start: %+v", cj)
	} else if len(aj) != 1 || aj[0].State != "running" || aj[0].Agent != 3 || aj[0].Step != "2.1" {
		t.Fatalf("the parent's AgentJobs on start: %+v", aj)
	} else if own != nil || len(parent.Jobs()) != 0 {
		t.Fatalf("a child's job reached the parent's own Jobs: own=%v jobs=%v", own, parent.Jobs())
	}
	waitFor(t, 10*time.Second, func() bool {
		cj, _, _ := got()
		return len(cj) == 1 && cj[0].State != "running"
	})
	if cj, aj, _ := got(); len(cj) != 1 || cj[0].State != "failed" || cj[0].Code != 1 || cj[0].Agent != 0 || cj[0].Step != "" {
		t.Errorf("the child's session on end: %+v", cj)
	} else if len(aj) != 1 || aj[0].State != "failed" || aj[0].Code != 1 || aj[0].Agent != 3 || aj[0].Step != "2.1" {
		t.Errorf("the parent's AgentJobs on end: %+v", aj)
	}
}
