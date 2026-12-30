package harness

import "testing"

// ClearDoneJobs drops finished jobs and keeps running ones, and pushes the
// list so every client sees it.
func TestClearDoneJobs(t *testing.T) {
	parallel(t)
	var pushed []JobInfo
	h := &Harness{bgJobs: map[int]*bgJob{
		1: {id: 1, done: true},
		2: {id: 2},
		3: {id: 3, done: true},
	}}
	h.cfg.OnJobs = func(js []JobInfo, _ bool) { pushed = js }
	if n := h.ClearDoneJobs(); n != 2 {
		t.Fatalf("cleared %d, want 2", n)
	}
	if len(h.bgJobs) != 1 || h.bgJobs[2] == nil {
		t.Fatalf("left %v, want only job 2", h.bgJobs)
	}
	if len(pushed) != 1 || pushed[0].ID != 2 {
		t.Errorf("pushed %+v, want only job 2", pushed)
	}
	if n := h.ClearDoneJobs(); n != 0 {
		t.Errorf("second clear dropped %d", n)
	}
}

// After an engine restart the new engine has no jobs, but clients still show
// the previous engine's finished rows (dund keeps its last jobs event). A
// clear must still push this engine's list, so those rows go.
func TestClearDoneJobsAfterRestartPushes(t *testing.T) {
	parallel(t)
	pushed := false
	var got []JobInfo
	h := &Harness{bgJobs: map[int]*bgJob{}}
	h.cfg.OnJobs = func(js []JobInfo, _ bool) { pushed, got = true, js }
	if n := h.ClearDoneJobs(); n != 0 {
		t.Fatalf("cleared %d, want 0", n)
	}
	if !pushed || len(got) != 0 {
		t.Fatalf("pushed=%v %+v, want an empty list pushed", pushed, got)
	}
}
