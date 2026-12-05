// Command cut writes a fold fixture from a trial's engine event log:
//
//	go run ./internal/foldfix/cut -name path-tracing-fold3 -fold 3 \
//	    -o internal/harness/testdata/foldfix/path-tracing-fold3.json.gz \
//	    .../agent/dun.jsonl
//
// The stderr beside the log (dun.stderr) is read for the numbers when it is
// there. See foldfix.FromEvents for what a cut carries and what it does not.
package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"

	"github.com/iodesystems/dun/internal/foldfix"
)

func main() {
	name := flag.String("name", "", "the fixture's name")
	fold := flag.Int("fold", 1, "cut before this fold (1-based)")
	out := flag.String("o", "", "where to write it (.gz: compressed)")
	flag.Parse()
	if flag.NArg() != 1 || *out == "" {
		fmt.Fprintln(os.Stderr, "usage: cut -name N -fold K -o out.json.gz path/to/dun.jsonl")
		os.Exit(2)
	}
	src := flag.Arg(0)
	stderr := filepath.Join(filepath.Dir(src), "dun.stderr")
	if _, err := os.Stat(stderr); err != nil {
		stderr = ""
	}
	f, err := foldfix.FromEvents(src, stderr, *fold)
	if err != nil {
		fmt.Fprintln(os.Stderr, "cut:", err)
		os.Exit(1)
	}
	f.Name = *name
	if err := f.Save(*out); err != nil {
		fmt.Fprintln(os.Stderr, "cut:", err)
		os.Exit(1)
	}
	fmt.Printf("%s: %d entries, %d chars (~%d tokens at %.2f), window %d budget %d; %s\n",
		*out, len(f.Entries), f.Chars(), int(float64(f.Chars())/f.CharsPerToken), f.CharsPerToken, f.Window, f.Budget, f.Note)
}
