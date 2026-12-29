package main

import (
	"bytes"
	"runtime"
	"strconv"
	"sync"
)

// The input reader (inputStream) is the only reader of dund's replies. A
// dund call made on it waits for a reply only it can read: before
// 2026-12-29 the person's /artifact chat sent plan_spawn from the reader
// and the engine took no input for the call's 2 minutes, the chat's report
// behind it. A control command that calls dund runs off the reader
// (ctrlCmdOffReader); peerLink.callFor refuses a call made on it at once,
// so a command missed there fails in its reply, not by a wedge.

// readers are the goroutine ids of the input readers running.
var readers sync.Map // int64 -> struct{}

// markReader records the calling goroutine as an input reader until the
// returned func runs.
func markReader() (unmark func()) {
	id := goid()
	readers.Store(id, struct{}{})
	return func() { readers.Delete(id) }
}

// onReader reports whether the calling goroutine is an input reader.
func onReader() bool {
	_, ok := readers.Load(goid())
	return ok
}

// goid is the calling goroutine's id, read from its stack header
// ("goroutine 18 [running]:"). Only for onReader: a dund call is not hot.
func goid() int64 {
	var buf [64]byte
	b := buf[:runtime.Stack(buf[:], false)]
	b = bytes.TrimPrefix(b, []byte("goroutine "))
	if i := bytes.IndexByte(b, ' '); i > 0 {
		b = b[:i]
	}
	n, _ := strconv.ParseInt(string(b), 10, 64)
	return n
}
