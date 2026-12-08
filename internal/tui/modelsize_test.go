package tui

import (
	"reflect"
	"testing"
	"unsafe"
)

// tuiModel is copied by value many times a message (tui.go, the note above the
// type). It was ~136 KB while it held its text fields by value: a third of a
// test's CPU went to GC, and every key paid for the copies. A field of 2 KB or
// more belongs behind a pointer, allocated fresh when its screen opens.
func TestTuiModelSize_StaysSmall(t *testing.T) {
	const ceiling = 16 << 10
	size := unsafe.Sizeof(tuiModel{})
	t.Logf("unsafe.Sizeof(tuiModel{}) = %d bytes", size)
	rt := reflect.TypeOf(tuiModel{})
	for i := 0; i < rt.NumField(); i++ {
		if f := rt.Field(i); f.Type.Size() >= 2<<10 {
			t.Errorf("field %s (%s) is %d bytes held by value: hold it behind a pointer", f.Name, f.Type, f.Type.Size())
		}
	}
	if size > ceiling {
		t.Errorf("tuiModel is %d bytes, over %d", size, ceiling)
	}
}
