package main

import (
	"bytes"
	"strings"
	"testing"
)

func TestRunGreetsTheWorld(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if code := run(nil, &stdout, &stderr); code != 0 || stdout.String() != "Hello, world!\n" || stderr.Len() != 0 {
		t.Errorf("run() = %d, stdout %q, stderr %q; want 0 and Hello, world!", code, stdout.String(), stderr.String())
	}
}

func TestRunRefusesArguments(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if code := run([]string{"fly", "away"}, &stdout, &stderr); code != 2 || stdout.Len() != 0 || !strings.Contains(stderr.String(), `"fly away"`) || !strings.Contains(stderr.String(), "usage:") {
		t.Errorf("run(fly away) = %d, stdout %q, stderr %q; want 2 and the usage", code, stdout.String(), stderr.String())
	}
}
