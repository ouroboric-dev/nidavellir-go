package main

import (
	"bytes"
	"strings"
	"testing"
)

func TestRunPrintsTheVersion(t *testing.T) {
	for _, args := range [][]string{nil, {"version"}} {
		var stdout, stderr bytes.Buffer
		if code := run(args, &stdout, &stderr); code != 0 || stdout.String() != "tool "+version+"\n" || stderr.Len() != 0 {
			t.Errorf("run(%q) = %d, stdout %q, stderr %q; want 0 and the version", args, code, stdout.String(), stderr.String())
		}
	}
}

func TestRunRefusesWhatItDoesNotKnow(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if code := run([]string{"fly", "away"}, &stdout, &stderr); code != 2 || stdout.Len() != 0 || !strings.Contains(stderr.String(), `"fly away"`) || !strings.Contains(stderr.String(), "usage:") {
		t.Errorf("run(fly away) = %d, stdout %q, stderr %q; want 2 and the usage", code, stdout.String(), stderr.String())
	}
}
