package main

import (
	"strings"
	"testing"
)

func TestReadCommitMessageLine(t *testing.T) {
	line, ok := readCommitMessageLine(strings.NewReader("my message\nmore\n"))
	if !ok || line != "my message" {
		t.Errorf("read = %q ok=%v, want \"my message\" true", line, ok)
	}

	line, ok = readCommitMessageLine(strings.NewReader("partial"))
	if ok || line != "partial" {
		t.Errorf("read before EOF = %q ok=%v, want \"partial\" false", line, ok)
	}

	line, ok = readCommitMessageLine(strings.NewReader(""))
	if ok || line != "" {
		t.Errorf("read on EOF = %q ok=%v, want empty false", line, ok)
	}
}

func TestBumpAcceptsMultiplePackages(t *testing.T) {
	ov := fixtureOverlay(t, nil, nil)
	_, _, err := execCmd(t, "bump", "dev-util/alpha", "dev-util/beta", "--overlay", ov, "--version", "2.0")
	if err == nil {
		t.Fatal("expected an error (no such packages), got success")
	}
	if strings.Contains(err.Error(), "at most 1 arg") || strings.Contains(err.Error(), "accepts at most") {
		t.Errorf("bump still rejects multiple args: %v", err)
	}
}
