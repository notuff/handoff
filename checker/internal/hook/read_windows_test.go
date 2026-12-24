package hook

import (
	"path/filepath"
	"testing"
	"time"
)

// An editor or a sync program can keep a file to itself for a moment.
func TestWaitsForAFileThatAnotherProgramHasOpen(t *testing.T) {
	s := newSession(t, open)
	s.stop()
	s.commit("notes.md")
	release, err := tryLock(filepath.Join(s.root, "HANDOFF.md"))
	if err != nil {
		t.Fatal(err)
	}
	time.AfterFunc(50*time.Millisecond, release)
	s.want("the file is free again after a moment", true, false)
}
