package speech

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/mcisback/montago-headless-video-editor/internal/errs"
)

func TestParse(t *testing.T) {
	// Shape and quirks of openai-whisper 20250625: leading spaces, float noise.
	tr, err := parse([]byte(`{"text":" Um, hi.","language":"en","segments":[{"id":0,"start":2.48,"end":3.1,"text":" Um, hi.","words":[
		{"word":" Um,","start":2.4800000000000004,"end":3.0,"probability":0.5623225569725037},{"word":" ","start":3.0,"end":3.0,"probability":0.1},
		{"word":" hi.","start":3.0,"end":3.1,"probability":0.98}]},{"id":1,"words":[]}]}`))
	if err != nil {
		t.Fatal(err)
	}
	if len(tr.Segments) != 1 || len(tr.Segments[0].Words) != 2 || tr.Segments[0].Words[0] != (Word{"Um,", 2.48, 3, 0.562}) || tr.Language != "en" {
		t.Fatalf("%+v", tr)
	}
	if _, err := parse([]byte("oops")); errs.From(err).Code != errs.Media {
		t.Error(err)
	}
}

func TestCheckNeverNeedsADownload(t *testing.T) {
	bin, _ := os.Executable()
	w := Whisper{Bin: bin, Models: t.TempDir()}
	code := func(o Options) errs.Code {
		_, err := w.Check(o)
		if err == nil {
			return ""
		}
		return errs.From(err).Code
	}
	if c := code(Options{}); c != errs.Unsupported {
		t.Errorf("no model: %s", c)
	}
	os.WriteFile(filepath.Join(w.Models, "large-v3-turbo.pt"), nil, 0o644)
	if o, err := w.Check(Options{}); err != nil || o.Model != "turbo" {
		t.Errorf("%v %v", o, err)
	}
	for o, want := range map[Options]errs.Code{{Model: "small"}: errs.Unsupported, {Model: "../evil"}: errs.Usage, {Language: "--help"}: errs.Usage, {Model: "turbo", Language: "it"}: ""} {
		if c := code(o); c != want {
			t.Errorf("%+v: %q, want %q", o, c, want)
		}
	}
	w.Bin = filepath.Join(w.Models, "missing")
	if c := code(Options{}); c != errs.Unsupported {
		t.Errorf("no command: %s", c)
	}
}
