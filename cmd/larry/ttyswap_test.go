package main

import (
	"bytes"
	"io"
	"os"
	"testing"
	"time"
)

// The reader must expose the same surface bubbletea's term.File check uses
// (io.ReadWriteCloser + Fd). A reader that lacks Fd silently skips raw mode
// in bubbletea: the terminal echoes keys and no individual keypresses reach
// the model (regression: hjkl/b broke when this wrapper was introduced).
var _ interface {
	io.ReadWriteCloser
	Fd() uintptr
} = (*ttySwapReader)(nil)

type readResult struct {
	n    int
	err  error
	data []byte
}

// startRead runs a Read in a goroutine and reports the outcome. A parked
// read blocks until release, so it must never run on the test goroutine.
func startRead(t *testing.T, s *ttySwapReader) chan readResult {
	t.Helper()
	ch := make(chan readResult, 1)
	go func() {
		buf := make([]byte, 8)
		n, err := s.Read(buf)
		ch <- readResult{n: n, err: err, data: append([]byte(nil), buf[:n]...)}
	}()
	return ch
}

func waitRead(t *testing.T, ch chan readResult) readResult {
	t.Helper()
	select {
	case r := <-ch:
		return r
	case <-time.After(5 * time.Second):
		t.Fatal("Read did not return")
		return readResult{}
	}
}

func TestTTYSwapReader_ParkBlocksRead(t *testing.T) {
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatalf("os.Pipe: %v", err)
	}
	defer func() { _ = r.Close() }()
	defer func() { _ = w.Close() }()

	s := &ttySwapReader{f: r}

	if got := s.Fd(); got != r.Fd() {
		t.Fatalf("Fd() = %d, want %d", got, r.Fd())
	}
	if _, err := s.Write([]byte("x")); err == nil {
		t.Fatal("Write must fail on a read-only pipe")
	}

	// Data is available, but while parked Read must not consume it.
	if _, err := w.Write([]byte("abc")); err != nil {
		t.Fatalf("write: %v", err)
	}
	s.hold()
	ch := startRead(t, s)
	select {
	case res := <-ch:
		t.Fatalf("parked Read returned early: %d, %v", res.n, res.err)
	case <-time.After(50 * time.Millisecond):
		// still blocked — good
	}
	s.release()
	res := waitRead(t, ch)
	// The woken read reports 0, nil (the read loop simply calls Read again);
	// the parked bytes stay in the pipe.
	if res.err != nil || res.n != 0 {
		t.Fatalf("woken Read = %d, %v, want 0, nil", res.n, res.err)
	}
	res = waitRead(t, startRead(t, s))
	if res.err != nil || res.n != 3 || !bytes.Equal(res.data, []byte("abc")) {
		t.Fatalf("Read after release = %d %q %v, want 3 \"abc\" nil", res.n, res.data, res.err)
	}

	// A second park must not deadlock release.
	s.hold()
	s.hold()
	s.release()
	if _, err := w.Write([]byte("def")); err != nil {
		t.Fatalf("write: %v", err)
	}
	res = waitRead(t, startRead(t, s))
	if res.err != nil || res.n != 3 || !bytes.Equal(res.data, []byte("def")) {
		t.Fatalf("Read = %d %q %v, want 3 \"def\" nil", res.n, res.data, res.err)
	}

	// Close must not close the underlying fd: the read loop (and the shell)
	// keep using stdin after the program shuts down.
	if err := s.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if _, err := w.Write([]byte("g")); err != nil {
		t.Fatalf("write after Close: %v", err)
	}
	res = waitRead(t, startRead(t, s))
	if res.err != nil || res.n != 1 || !bytes.Equal(res.data, []byte("g")) {
		t.Fatalf("Read after Close = %d %q %v, want 1 \"g\" nil", res.n, res.data, res.err)
	}

	// release with no hold is a no-op and safe.
	s.release()

	// A parked read must wake with 0, nil when released from another goroutine.
	if _, err := w.Write([]byte("h")); err != nil {
		t.Fatalf("write: %v", err)
	}
	s.hold()
	ch = startRead(t, s)
	time.Sleep(20 * time.Millisecond)
	s.release()
	res = waitRead(t, ch)
	if res.err != nil || res.n != 0 {
		t.Fatalf("parked Read after release = %d, %v, want 0, nil", res.n, res.err)
	}
	// And the data survives for the next read.
	if _, err := w.Write([]byte("i")); err != nil {
		t.Fatalf("write: %v", err)
	}
	res = waitRead(t, startRead(t, s))
	// "h" (survived the parked read) plus "i" arrive together.
	if res.err != nil || res.n != 2 || !bytes.Equal(res.data, []byte("hi")) {
		t.Fatalf("final Read = %d %q %v, want 2 \"hi\"", res.n, res.data, res.err)
	}
}
