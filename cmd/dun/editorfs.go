package main

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/iodesystems/dun/proto"
)

// editorFSWait is how long the engine waits for the ACP bridge to answer an
// editor_fs request; past it the file tool uses the disk and says so.
const editorFSWait = 10 * time.Second

// editorFS sends editor_fs requests and hands each the bridge's answer
// (control "editor", "fs <json>", editorCmd).
type editorFS struct {
	emit func(any)
	mu   sync.Mutex
	n    int
	wait map[string]chan proto.EditorFsReply
}

func newEditorFS(emit func(any)) *editorFS {
	return &editorFS{emit: emit, wait: map[string]chan proto.EditorFsReply{}}
}

// call is harness.Config.EditorFS: op read or write, through the editor.
func (e *editorFS) call(ctx context.Context, op, path, content string) (string, error) {
	e.mu.Lock()
	e.n++
	id := fmt.Sprintf("fs%d", e.n)
	ch := make(chan proto.EditorFsReply, 1)
	e.wait[id] = ch
	e.mu.Unlock()
	defer func() {
		e.mu.Lock()
		delete(e.wait, id)
		e.mu.Unlock()
	}()
	e.emit(&proto.EditorFs{ID: id, Op: op, Path: path, Content: content})
	select {
	case r := <-ch:
		if r.Error != "" {
			return "", errors.New(r.Error)
		}
		return r.Content, nil
	case <-time.After(editorFSWait):
		return "", fmt.Errorf("the editor did not answer in %s", editorFSWait)
	case <-ctx.Done():
		return "", ctx.Err()
	}
}

// reply hands r to its request; one no request waits for is dropped.
func (e *editorFS) reply(r proto.EditorFsReply) {
	e.mu.Lock()
	ch := e.wait[r.ID]
	delete(e.wait, r.ID)
	e.mu.Unlock()
	if ch != nil {
		ch <- r
	}
}
