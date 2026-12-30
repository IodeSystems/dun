package yourasks

import (
	"encoding/json"
	"log"

	"github.com/iodesystems/dun/proto"
)

// SideFile is the store's second file in its State: the fields an older
// dund does not know (F20, docs/notes/improve-process.md), by item id:
// its findings, folder, fix, lessons, refusal and acts.
// An older dund reads File into its own YourAsk, drops the fields it does
// not know and writes File again (a rollback): kept here, they are read
// back at the next Open of a dund that knows them.
const SideFile = "your-asks-findings.json"

// sideItem is one item's fields in SideFile.
type sideItem struct {
	Findings []proto.Finding       `json:"findings,omitempty"`
	Folder   string                `json:"folder,omitempty"`
	Fixes    string                `json:"fixes,omitempty"`
	Lessons  []proto.LessonOutcome `json:"lessons,omitempty"`
	Refused  string                `json:"refused,omitempty"`
	Acts     []proto.Act           `json:"acts,omitempty"`
}

// sideOf takes it's SideFile fields off it: what they were, and whether
// it has any.
func sideOf(it *proto.YourAsk) (sideItem, bool) {
	x := sideItem{Findings: it.Findings, Folder: it.Folder, Fixes: it.Fixes, Lessons: it.Lessons, Refused: it.Refused, Acts: it.Acts}
	it.Findings, it.Folder, it.Fixes, it.Lessons, it.Refused, it.Acts = nil, "", "", nil, "", nil
	return x, len(x.Findings) > 0 || x.Folder != "" || x.Fixes != "" || len(x.Lessons) > 0 || x.Refused != "" || len(x.Acts) > 0
}

// into puts x's fields on it; a field x leaves empty keeps it's (File
// written by a dund that kept them there).
func (x sideItem) into(it *proto.YourAsk) {
	if len(x.Findings) > 0 {
		it.Findings = x.Findings
	}
	if x.Folder != "" {
		it.Folder = x.Folder
	}
	if x.Fixes != "" {
		it.Fixes = x.Fixes
	}
	if len(x.Lessons) > 0 {
		it.Lessons = x.Lessons
	}
	if x.Refused != "" {
		it.Refused = x.Refused
	}
	if len(x.Acts) > 0 {
		it.Acts = x.Acts
	}
}

// readSide puts SideFile's fields on items.
func readSide(st State, items []proto.YourAsk) {
	b, err := st.ReadState(SideFile)
	if err != nil || len(b) == 0 {
		return
	}
	var side map[string]sideItem
	if err := json.Unmarshal(b, &side); err != nil {
		log.Printf("your asks: %s: %v (kept as %s.bad)", SideFile, err, SideFile)
		_ = st.WriteState(SideFile+".bad", b)
		return
	}
	for i := range items {
		if x, ok := side[items[i].ID]; ok {
			x.into(&items[i])
		}
	}
}

// splitSide is items for File, without SideFile's fields, and SideFile's.
func splitSide(items []proto.YourAsk) ([]proto.YourAsk, map[string]sideItem) {
	main := make([]proto.YourAsk, len(items))
	side := map[string]sideItem{}
	for i, it := range items {
		if x, ok := sideOf(&it); ok {
			side[it.ID] = x
		}
		main[i] = it
	}
	return main, side
}
