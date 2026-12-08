//go:build linux

// The pty handoff test is Linux-specific: /dev/ptmx, TIOCSPTLCK, TIOCGPTN,
// and TCGETS have no portable equivalents, and the race it pins down
// (O_NONBLOCK tty + blocked read(2)) is a Linux kernel behaviour.

package main

import (
	"fmt"
	"io"
	"os"
	"sync"
	"syscall"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"golang.org/x/sys/unix"
)

// The swap reader must also satisfy cancelreader.File (Read+Write+Close+Fd+
// Name). Without Name, bubbletea's input reader falls back to the
// non-cancellable reader: Cancel cannot interrupt a read(2) already in
// flight, so ReleaseTerminal cannot stop the read loop and the editor handoff
// races the TUI for stdin (regression: nvim takes the tty, sets stdin
// O_NONBLOCK, and the racing read loop died with "read /dev/stdin: resource
// temporarily unavailable").
var _ interface {
	io.ReadWriteCloser
	Fd() uintptr
	Name() string
} = (*ttySwapReader)(nil)

// openPtyPair returns a connected master/slave pty pair. The program reads
// input through ttySwapReader over the slave; the test drives keystrokes and
// reads nothing from the master beyond keeping the pair alive.
func openPtyPair(t *testing.T) (master, slave *os.File) {
	t.Helper()
	m, err := os.OpenFile("/dev/ptmx", os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		t.Skipf("ptmx unavailable: %v", err)
	}
	t.Cleanup(func() { _ = m.Close() })
	if err := unix.IoctlSetPointerInt(int(m.Fd()), unix.TIOCSPTLCK, 0); err != nil {
		t.Skipf("cannot unlock pty: %v", err)
	}
	n, err := unix.IoctlGetUint32(int(m.Fd()), unix.TIOCGPTN)
	if err != nil {
		t.Skipf("TIOCGPTN: %v", err)
	}
	s, err := os.OpenFile(fmt.Sprintf("/dev/pts/%d", n),
		os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		t.Skipf("open pts: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return m, s
}

// suspendProbe is a minimal model exercising the suspend hook: 'e' hands the
// terminal to a fake $EDITOR, 'q' quits. The fake editor grabs the tty the
// way nvim does — it sets stdin O_NONBLOCK for the duration of the session —
// which is exactly what killed the real read loop.
type suspendProbe struct {
	suspend       func(func()) error
	slaveFd       int
	editorStarted chan struct{} // one send per editor session
	ttyCooked     chan bool     // one send per editor session

	mu   sync.Mutex
	keys []string
}

func (m *suspendProbe) Init() tea.Cmd { return nil }

func (m *suspendProbe) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	km, ok := msg.(tea.KeyMsg)
	if !ok {
		return m, nil
	}
	m.mu.Lock()
	m.keys = append(m.keys, km.String())
	m.mu.Unlock()
	switch km.String() {
	case "e":
		return m, func() tea.Msg {
			if err := m.suspend(func() {
				m.editorStarted <- struct{}{}
				// The editor must find the terminal released: bubbletea's
				// raw mode undone, input reader stopped. The old wiring
				// left raw mode and a live read loop racing the editor.
				m.ttyCooked <- termiosIsCooked(m.slaveFd)
				// Simulate nvim: the editor owns the tty and puts it in
				// non-blocking mode until it exits.
				_ = syscall.SetNonblock(m.slaveFd, true)
				time.Sleep(300 * time.Millisecond)
				_ = syscall.SetNonblock(m.slaveFd, false)
			}); err != nil {
				panic(err) // a failed handoff must fail the test
			}
			return nil
		}
	case "q":
		return m, tea.Quit
	}
	return m, nil
}

func (m *suspendProbe) View() string { return "probe" }

// termiosIsCooked reports whether the fd is back in canonical mode — i.e.
// the TUI's raw mode was undone for the editor.
func termiosIsCooked(fd int) bool {
	t, err := unix.IoctlGetTermios(fd, unix.TCGETS)
	if err != nil {
		return false
	}
	return t.Lflag&unix.ICANON != 0
}

// TestWireSuspend_EditorOwnsTheTTY drives the real failure: press 'e' in the
// commit dialog while the program's input read loop is blocked on the tty,
// then have the "editor" seize the tty in non-blocking mode. The program must
// survive (its reader released for the editor's duration) and keep working
// after the editor exits. A second handoff pins the release→restore→release
// cycle: the renderer restart and reader re-init must work repeatedly.
func TestWireSuspend_EditorOwnsTheTTY(t *testing.T) {
	master, slave := openPtyPair(t)

	input := &ttySwapReader{f: slave}
	m := &suspendProbe{
		slaveFd:       int(slave.Fd()),
		editorStarted: make(chan struct{}, 2),
		ttyCooked:     make(chan bool, 2),
	}
	p := tea.NewProgram(m, tea.WithInput(input), tea.WithOutput(io.Discard))
	m.suspend = wireSuspend(p, input)

	errCh := make(chan error, 1)
	go func() {
		_, err := p.Run()
		errCh <- err
	}()

	write := func(s string) {
		t.Helper()
		if _, err := master.WriteString(s); err != nil {
			t.Fatalf("write %q: %v", s, err)
		}
	}
	waitEditor := func(which string) {
		t.Helper()
		select {
		case <-m.editorStarted:
		case err := <-errCh:
			t.Fatalf("program died during the %s editor handoff: %v", which, err)
		case <-time.After(5 * time.Second):
			t.Fatalf("editor never started (%s)", which)
		}
		select {
		case cooked := <-m.ttyCooked:
			if !cooked {
				t.Fatalf("editor saw a raw terminal on the %s open: the TUI never released it", which)
			}
		case err := <-errCh:
			t.Fatalf("program died during the %s editor handoff: %v", which, err)
		case <-time.After(2 * time.Second):
			t.Fatalf("editor never checked the terminal state (%s)", which)
		}
	}

	// Let the read loop start and block on the tty before the first key.
	time.Sleep(300 * time.Millisecond)
	write("e")
	waitEditor("first")

	// One keypress lands while the editor owns the tty. By now the
	// program's read loop has either been cancelled (fixed wiring) or is
	// still blocked in read(2) from before the handoff (old wiring): the
	// byte is stolen from the editor and lost. The editor also grabs the
	// tty in non-blocking mode the way nvim does — the racing blocked read
	// can die on it ("read /dev/stdin: resource temporarily unavailable").
	time.Sleep(25 * time.Millisecond)
	write("x")

	// The editor session ends; the terminal and read loop come back.
	time.Sleep(600 * time.Millisecond)

	// Second handoff: release→restore→release must work repeatedly.
	write("e")
	waitEditor("second")
	time.Sleep(25 * time.Millisecond)
	write("y")
	time.Sleep(600 * time.Millisecond)

	write("q")

	select {
	case err := <-errCh:
		if err != nil {
			t.Fatalf("program died: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("program never quit")
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	// Keys typed during each editor session must reach the model after the
	// terminal is restored, not be stolen by a read loop that never stopped.
	seen := map[string]bool{}
	for _, k := range m.keys {
		seen[k] = true
	}
	for _, want := range []string{"x", "y", "q"} {
		if !seen[want] {
			t.Errorf("keys seen: %v, want %q recovered", m.keys, want)
		}
	}
}
