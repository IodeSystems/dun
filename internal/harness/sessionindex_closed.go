package harness

// sessionindex_closed.go — other sessions' folded history (docs/rag.md,
// "Retention of session documents"). Each session's span files and their
// dund documents outlive the session: /discard keeps them, stamps the folds
// directory closed (a ".closed" file holding the unix time, which the sync's
// *.md glob skips), and the project's other sessions search them. A start of
// dun prunes the ones closed more than SessionKeepDays ago.
// /discard --forget removes them at once (ForgetSessionFolds).

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/iodesystems/dun/internal/mcpserver"
	"github.com/iodesystems/dun/proto"
)

// SessionKeepDays is how long a closed session's folded history is kept.
const SessionKeepDays = mcpserver.SessionKeepDefault

const closedMark = ".closed"

func markFoldsClosed(dir string, now time.Time) {
	if st, err := os.Stat(dir); err != nil || !st.IsDir() {
		return
	}
	_ = os.WriteFile(filepath.Join(dir, closedMark), []byte(strconv.FormatInt(now.Unix(), 10)+"\n"), 0o600)
}

// KeepSessionFolds makes sure dund holds the closed session's spans (a span
// written while dund was down is sent now); the files stay. An error means
// dund did not take them: they are indexed at no later point, but remain files.
func KeepSessionFolds(link RagLink, root, id string) error {
	if link == nil {
		return nil
	}
	x := &dundSessionIndex{link: link, project: mcpserver.RaglitProject(root), session: id,
		dir: foldsDir(SessionFile(root, id)), logs: RootDir(root)}
	files := x.spanFiles()
	if len(files) == 0 {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), ragReplyTimeout)
	defer cancel()
	_, err := link.Sync(ctx, proto.RagSync{Project: x.project, Index: sessionsIndex, Files: files})
	return err
}

// PruneClosedFolds removes the folded history of sessions closed more than
// keepDays before now: the documents from dund (a forget dund does not take
// is kept to retry, as ForgetSessionFolds) and the span files. It returns
// the session ids it pruned. A directory with no stamp is a live or pruned-by-rule
// session's and stays.
func PruneClosedFolds(link RagLink, root string, now time.Time, keepDays int) []string {
	dirs, _ := filepath.Glob(filepath.Join(RootDir(root), "*.folds"))
	var gone []string
	for _, dir := range dirs {
		b, err := os.ReadFile(filepath.Join(dir, closedMark))
		if err != nil {
			continue
		}
		at, err := strconv.ParseInt(strings.TrimSpace(string(b)), 10, 64)
		if err != nil || now.Sub(time.Unix(at, 0)) < time.Duration(keepDays)*24*time.Hour {
			continue
		}
		id := strings.TrimSuffix(filepath.Base(dir), ".folds")
		// A forget dund does not take is queued to retry; one not even queued
		// leaves the files, and the next prune tries again.
		if err := ForgetSessionFolds(link, root, id); err != nil && !strings.Contains(err.Error(), "kept to retry") {
			continue
		}
		_ = os.RemoveAll(dir)
		gone = append(gone, id)
	}
	return gone
}

// searchOthers is the project's spans outside this session, best first.
func (x *dundSessionIndex) searchOthers(ctx context.Context, q string, n int) ([]proto.RagHit, error) {
	r, err := x.link.Search(ctx, proto.RagSearch{Project: x.project, Index: sessionsIndex, Query: q, Limit: n + 8})
	if err != nil {
		return nil, err
	}
	var out []proto.RagHit
	for _, hit := range r.Hits {
		if strings.HasPrefix(strings.TrimPrefix(hit.Path, "file://"), x.dir+string(filepath.Separator)) {
			continue
		}
		out = append(out, hit)
		if len(out) == n {
			break
		}
	}
	return out, nil
}
