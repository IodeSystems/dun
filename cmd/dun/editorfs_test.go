package main

import (
	"context"
	"testing"

	"github.com/iodesystems/dun/proto"
)

// A request is answered by the reply of its id; an error reply is an error.
func TestEditorFSCall(t *testing.T) {
	var fs *editorFS
	fs = newEditorFS(func(p any) {
		r := p.(*proto.EditorFs)
		go func() {
			fs.reply(proto.EditorFsReply{ID: "fs99"}) // no such request: dropped
			if r.Op == "read" {
				fs.reply(proto.EditorFsReply{ID: r.ID, Content: "buf:" + r.Path})
				return
			}
			fs.reply(proto.EditorFsReply{ID: r.ID, Error: "read-only"})
		}()
	})
	if got, err := fs.call(context.Background(), "read", "/w/a", ""); err != nil || got != "buf:/w/a" {
		t.Errorf("read: %q %v", got, err)
	}
	if _, err := fs.call(context.Background(), "write", "/w/a", "x"); err == nil || err.Error() != "read-only" {
		t.Errorf("write: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	quiet := newEditorFS(func(any) {})
	if _, err := quiet.call(ctx, "read", "/w/a", ""); err == nil {
		t.Error("no answer, no error")
	}
}
