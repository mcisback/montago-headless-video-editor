package engine

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/mcisback/montago-headless-video-editor/internal/media"
)

func TestAnalysisIsKeptUntilTheFileChanges(t *testing.T) {
	t.Parallel()
	r := newRig(t, "30")
	r.talk()
	o := media.AnalyzeOptions{Kinds: []string{"silence"}}
	analyze := func() *media.Analysis {
		a, err := r.eng.Analyze(context.Background(), "", "talk.mkv", o)
		if err != nil {
			t.Fatal(err)
		}
		return a
	}
	first := analyze()
	files, _ := filepath.Glob(filepath.Join(r.dir, ".montago", "montago", "analysis", "*.json"))
	if len(files) != 1 {
		t.Fatal(files)
	}
	// Prove that the stored result is used, by marking it.
	os.WriteFile(files[0], []byte(`{"silence":[]}`), 0o644)
	if a := analyze(); len(a.Silence) != 0 {
		t.Error("computed again")
	}
	os.WriteFile(files[0], []byte(`{"sil`), 0o644)
	if a := analyze(); len(a.Silence) != len(first.Silence) {
		t.Error("a damaged entry was used")
	}
	os.WriteFile(files[0], []byte(`{"silence":[]}`), 0o644)
	later := time.Now().Add(time.Hour)
	if err := os.Chtimes(filepath.Join(r.dir, "talk.mkv"), later, later); err != nil {
		t.Fatal(err)
	}
	if a := analyze(); len(a.Silence) != len(first.Silence) {
		t.Error("a stale entry was used")
	}
	o.SilenceDb = -90
	analyze()
	if files, _ = filepath.Glob(filepath.Join(r.dir, ".montago", "montago", "analysis", "*.json")); len(files) != 3 {
		t.Errorf("%d entries", len(files))
	}
}
