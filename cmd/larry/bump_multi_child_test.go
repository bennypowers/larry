package main

import (
	"context"
	"fmt"
	"io"
	"strings"
	"testing"
	"time"

	"bennypowers.dev/larry/internal/cli"
)

func TestParseTestProgressCommitMessage(t *testing.T) {
	line := `larry-progress:{"kind":4,"message":"bump: a/b 1.0 → 1.1"}`
	got, ok := parseTestProgress(line)
	if !ok {
		t.Fatalf("parseTestProgress(%q) did not parse", line)
	}
	if got.CommitMessage != "bump: a/b 1.0 → 1.1" {
		t.Errorf("CommitMessage = %q", got.CommitMessage)
	}
	if got.Done || got.Failed {
		t.Errorf("commit message event flagged as terminal: %+v", got)
	}
}

// TestBumpMultiChildProtocol drives the real child-protocol: a stub larry
// proposes a commit message, reads the final one from stdin, and reports it.
func TestBumpMultiChildProtocol(t *testing.T) {
	stubExecutable(t, `#!/bin/sh
echo 'larry-progress:{"kind":0,"steps":["bump: a/b","prepare: a/b","bump: c/d","prepare: c/d","commit"]}'
echo 'larry-progress:{"kind":4,"message":"suggested message"}'
read -r msg
echo "replied: $msg"
echo 'larry-progress:{"kind":2}'
`)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	stdinR, stdinW := io.Pipe()
	lines := make(chan string, 16)
	var commitMessage string
	done := make(chan error, 1)
	go func() {
		done <- buildUpstreamActions("/tmp/overlay", false).BumpMulti(ctx, []string{"a/b", "c/d"},
			func(line string) { lines <- line },
			func(p cli.ActionProgress) {
				if p.CommitMessage != "" {
					commitMessage = p.CommitMessage
					_, _ = fmt.Fprintln(stdinW, "edited message")
				}
			},
			stdinR)
	}()

	gotLines := 0
	timeout := time.After(5 * time.Second)
replied:
	for {
		select {
		case line := <-lines:
			gotLines++
			if strings.HasPrefix(line, "replied: ") {
				break replied
			}
		case <-timeout:
			t.Fatalf("child never replied; lines seen: %d", gotLines)
		}
	}
	_ = stdinW.Close()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("BumpMulti: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("BumpMulti did not return")
	}
	if commitMessage != "suggested message" {
		t.Errorf("CommitMessage = %q, want the child's suggestion", commitMessage)
	}
}

func TestBumpMultiChildFallbackOnStdinEOF(t *testing.T) {
	stubExecutable(t, `#!/bin/sh
read -r msg
if [ -z "$msg" ]; then echo "replied: (fallback)"; else echo "replied: $msg"; fi
`)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	stdinR, stdinW := io.Pipe()
	lines := make(chan string, 16)
	done := make(chan error, 1)
	go func() {
		done <- buildUpstreamActions("/tmp/overlay", false).BumpMulti(ctx, []string{"a/b"},
			func(line string) { lines <- line },
			func(cli.ActionProgress) {},
			stdinR)
	}()
	// Close the pipe without writing: the child must fall back to its own
	// suggested message (EOF).
	_ = stdinW.Close()

	gotReply := false
	timeout := time.After(5 * time.Second)
	for !gotReply {
		select {
		case line := <-lines:
			if strings.HasPrefix(line, "replied: ") {
				if line != "replied: (fallback)" {
					t.Errorf("line = %q, want the fallback", line)
				}
				gotReply = true
			}
		case <-timeout:
			t.Fatal("child never replied")
		}
	}
	select {
	case err := <-done:
		if err != nil {
			t.Errorf("BumpMulti: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("BumpMulti did not return")
	}
}
