package port

import (
	"context"
	"errors"
	"math"
	"sort"
	"strings"
	"unicode"

	"github.com/iodesystems/dun/internal/rag"
)

// rrfK is reciprocal rank fusion's constant, the usual 60.
const rrfK = 60

// Search ranks the space's fragments for query by FTS5's bm25 and, with an
// Embedder, fuses that with a cosine ranking of the fragments' vectors
// (reciprocal rank fusion). The vector ranking is a brute-force scan, which
// a host's space can afford; raglit's vector search is for when it cannot.
func (b *Backend) Search(ctx context.Context, sp rag.Space, query string, limit int) ([]rag.Hit, error) {
	if strings.TrimSpace(query) == "" {
		return nil, errors.New("rag: an empty query")
	}
	s, err := b.space(sp, false)
	if err != nil || s == nil {
		return nil, err
	}
	if limit <= 0 {
		limit = 10
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	text, err := s.textRank(ctx, query, limit*3)
	if err != nil {
		return nil, err
	}
	ranks := [][]int64{text}
	if b.opt.Embedder != nil {
		qv, err := b.opt.Embedder.EmbedQuery(ctx, query)
		if err != nil {
			return nil, err
		}
		vec, err := s.vectorRank(ctx, qv, limit*3)
		if err != nil {
			return nil, err
		}
		ranks = append(ranks, vec)
	}
	score := map[int64]float64{}
	for _, r := range ranks {
		for i, id := range r {
			score[id] += 1 / float64(rrfK+i+1)
		}
	}
	ids := make([]int64, 0, len(score))
	for id := range score {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool {
		if score[ids[i]] != score[ids[j]] {
			return score[ids[i]] > score[ids[j]]
		}
		return ids[i] < ids[j]
	})
	if len(ids) > limit {
		ids = ids[:limit]
	}
	out := make([]rag.Hit, 0, len(ids))
	for _, id := range ids {
		h := rag.Hit{Score: score[id]}
		if err := s.db.QueryRowContext(ctx, `SELECT d.path, d.title, f.text FROM fragments f JOIN documents d ON d.id = f.doc_id WHERE f.id = ?`,
			id).Scan(&h.Path, &h.Title, &h.Text); err != nil {
			return nil, err
		}
		out = append(out, h)
	}
	return out, nil
}

// textRank is the fragment ids best matching query's words, best first.
func (s *space) textRank(ctx context.Context, query string, n int) ([]int64, error) {
	match := ftsQuery(query)
	if match == "" {
		return nil, nil
	}
	rows, err := s.db.QueryContext(ctx, `SELECT rowid FROM fragments_fts WHERE fragments_fts MATCH ? ORDER BY bm25(fragments_fts) LIMIT ?`, match, n)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// ftsQuery is query's words, each quoted (so no word is read as FTS5
// syntax) and any of them matching.
func ftsQuery(q string) string {
	words := strings.FieldsFunc(q, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
	for i, w := range words {
		words[i] = `"` + w + `"`
	}
	return strings.Join(words, " OR ")
}

// vectorRank is the fragment ids nearest qv by cosine, best first.
func (s *space) vectorRank(ctx context.Context, qv []float32, n int) ([]int64, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, vec FROM fragments WHERE vec IS NOT NULL`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	type scored struct {
		id  int64
		cos float64
	}
	var all []scored
	for rows.Next() {
		var id int64
		var b []byte
		if err := rows.Scan(&id, &b); err != nil {
			return nil, err
		}
		// Only what points the query's way: a fragment orthogonal to it (or
		// opposed) is no answer, however few the fragments are.
		if v := decodeVec(b); len(v) == len(qv) {
			if c := cosine(qv, v); c > 0 {
				all = append(all, scored{id, c})
			}
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	sort.Slice(all, func(i, j int) bool { return all[i].cos > all[j].cos })
	if len(all) > n {
		all = all[:n]
	}
	out := make([]int64, len(all))
	for i, x := range all {
		out[i] = x.id
	}
	return out, nil
}

func cosine(a, b []float32) float64 {
	var dot, na, nb float64
	for i := range a {
		dot += float64(a[i]) * float64(b[i])
		na += float64(a[i]) * float64(a[i])
		nb += float64(b[i]) * float64(b[i])
	}
	if na == 0 || nb == 0 {
		return 0
	}
	return dot / (math.Sqrt(na) * math.Sqrt(nb))
}
