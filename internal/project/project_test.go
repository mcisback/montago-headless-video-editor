package project

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mcisback/montago-headless-video-editor/internal/rational"
)

const sample = `{"schemaVersion":1,"name":"Demo","settings":{"width":1920,"height":1080,"frameRate":{"num":30,"den":1},"sampleRate":48000},
"assets":[{"id":"asset_001","path":"./media/footage.mp4","type":"video"}],
"sequences":[{"id":"main","tracks":[{"id":"V1","type":"video","clips":[{"id":"clip_001","assetId":"asset_001","timelineStartFrames":0,"sourceInFrames":60,"durationFrames":300,
"effects":[{"type":"transform","params":{"scale":1.2,"opacity":1}}]}]}]}]}`

func TestDecodeSample(t *testing.T) {
	p, err := Decode([]byte(sample))
	if err != nil {
		t.Fatal(err)
	}
	if err := p.Validate(); err != nil {
		t.Fatal(err)
	}
	a, _ := p.Encode()
	q, err := Decode(a)
	if err != nil {
		t.Fatal(err)
	}
	if b, _ := q.Encode(); !bytes.Equal(a, b) {
		t.Fatal("serialization is not stable")
	}
}

func TestRejects(t *testing.T) {
	for _, c := range [][3]string{
		{`"name":"Demo"`, `"name":"Demo","extra":1`, "schema"},
		{`"schemaVersion":1`, `"schemaVersion":9`, "version 9"},
		{`"durationFrames":300`, `"durationFrames":0`, "schema"},
		{`"scale":1.2`, `"scale":"big"`, "expected a number"},
		{`"scale":1.2`, `"zoom":1.2`, "no parameter"},
		{`"assetId":"asset_001"`, `"assetId":"nope"`, "unknown asset"},
		{`"num":30`, `"num":0`, "schema"},
		{`"type":"transform"`, `"type":"gain"`, "audio effect"},
	} {
		p, err := Decode([]byte(strings.Replace(sample, c[0], c[1], 1)))
		if err == nil {
			err = p.Validate()
		}
		if err == nil || !strings.Contains(err.Error(), c[2]) {
			t.Errorf("%s: %v", c[1], err)
		}
	}
}

func TestHistory(t *testing.T) {
	s := Store{filepath.Join(t.TempDir(), "montago.json")}
	p := &Project{SchemaVersion: 1, Name: "0", Settings: Settings{640, 360, rational.Rational{Num: 30, Den: 1}, 48000}, Assets: []*Asset{}, Sequences: []*Sequence{}}
	if err := s.Create(p); err != nil {
		t.Fatal(err)
	}
	if err := s.Create(p); err == nil {
		t.Fatal("overwrote an existing project")
	}
	rename := func(n string) {
		t.Helper()
		if _, err := s.Update("rename", true, func(p *Project) error { p.Name = n; return nil }); err != nil {
			t.Fatal(err)
		}
	}
	name := func(want string) {
		t.Helper()
		p, err := s.Load()
		if err != nil || p.Name != want {
			t.Fatalf("name %v %v, want %s", p, err, want)
		}
	}
	step := func(d int, want string) {
		t.Helper()
		if _, err := s.Step(d); err != nil {
			t.Fatal(err)
		}
		name(want)
	}
	rename("1")
	rename("2")
	step(-1, "1")
	step(-1, "0")
	if _, err := s.Step(-1); err == nil {
		t.Fatal("undid creation")
	}
	step(1, "1")
	rename("3") // discards "2"
	if _, err := s.Step(1); err == nil {
		t.Fatal("redo after a new edit")
	}
	// A hand edit becomes its own revision.
	b, _ := os.ReadFile(s.Path)
	os.WriteFile(s.Path, bytes.Replace(b, []byte(`"3"`), []byte(`"hand"`), 1), 0o644)
	rename("4")
	step(-1, "hand")
	step(-1, "3")
	step(-1, "1")
}

func FuzzDecode(f *testing.F) {
	f.Add([]byte(sample))
	f.Fuzz(func(t *testing.T, b []byte) {
		if p, err := Decode(b); err == nil {
			p.Problems()
		}
	})
}
