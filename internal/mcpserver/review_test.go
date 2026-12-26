package mcpserver

import (
	"context"
	"fmt"
	"path/filepath"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/mcisback/montago-headless-video-editor/internal/speech/speechtest"
)

func TestMain(m *testing.M) { speechtest.Main(m) }

// An agent transcribes, cuts by words, captions, reviews, corrects what the check
// finds, and delivers, using tools only. Not parallel: the recognizer is chosen by
// environment variables.
func TestEditAndReviewLoop(t *testing.T) {
	speechtest.Install(t,
		[]speechtest.Word{{Word: "Um", Start: 1, End: 1.5, Confidence: 0.6}, {Word: "welcome", Start: 1.5, End: 2, Confidence: 0.9}, {Word: "everyone.", Start: 2, End: 2.6, Confidence: 0.9}})
	_, s := workspace(t)
	st, ct := mcp.NewInMemoryTransports()
	if _, err := s.Connect(context.Background(), st, nil); err != nil {
		t.Fatal(err)
	}
	c := connect(t, ct)
	c.call("project_create", obj{"name": "talk", "width": 320, "height": 180})
	c.call("media_import", obj{"paths": []string{"a.mp4"}})
	sheet := func(args obj) map[string]any {
		t.Helper()
		r, v := c.raw("contact_sheet", args)
		img, ok := r.Content[len(r.Content)-1].(*mcp.ImageContent)
		if !ok || img.MIMEType != "image/jpeg" || string(img.Data[:2]) != "\xff\xd8" {
			t.Fatalf("contact sheet %v", v)
		}
		return v
	}
	if v := sheet(obj{"asset": "a.mp4", "count": 6, "width": 160}); len(v["cells"].([]any)) != 6 {
		t.Errorf("%v", v)
	}
	job := c.call("media_transcribe", obj{"asset": "a.mp4"})
	if job["state"] != "succeeded" || job["kind"] != "transcribe" || fmt.Sprint(job["result"].(obj)["words"]) != "3" {
		t.Fatalf("%v", job)
	}
	c.call("transaction_apply", obj{"operations": []obj{
		{"op": "track_add", "args": obj{"type": "video"}}, {"op": "track_add", "args": obj{"type": "video"}}, {"op": "track_add", "args": obj{"type": "audio"}},
		{"op": "clip_add", "args": obj{"asset": "a.mp4", "track": "V1", "audioTrack": "A1", "out": "4s"}},
		{"op": "timeline_remove_words", "args": obj{"phrases": []string{"um"}}},
		{"op": "title_add", "args": obj{"text": "Welcome", "track": "V2", "at": "0", "duration": "1s", "id": "title", "x": 150}},
		{"op": "caption_from_speech", "args": obj{}},
	}})
	heard := c.call("transcript_inspect", nil)["lines"].([]any)
	if l := heard[0].(obj); len(heard) != 1 || l["text"] != "welcome everyone." || fmt.Sprint(l["startFrames"]) != "30" {
		t.Errorf("%v", heard)
	}
	report := func(args obj) map[string]any {
		t.Helper()
		j := c.call("render_check", args)
		if j["state"] != "succeeded" {
			t.Fatalf("%v", j)
		}
		return j["result"].(obj)
	}
	r := report(nil)
	f := r["findings"].([]any)[0].(obj)
	if r["passed"] != false || f["code"] != "text_cut_off" || fmt.Sprint(f["clips"]) != "[title]" {
		t.Fatalf("%v", r)
	}
	c.call("effect_update", obj{"effect": "fx_001", "params": obj{"x": 0}})
	if r = report(nil); r["passed"] != true {
		t.Errorf("after the correction: %v", r)
	}
	if v := sheet(obj{"count": 4}); fmt.Sprint(v["cells"].([]any)[0].(obj)["clips"]) != "[clip_001 title]" {
		t.Errorf("%v", v)
	}
	job = c.call("render_start", obj{"output": "final.mp4"})
	if job = c.call("render_status", obj{"job": job["id"], "waitSeconds": 30}); job["state"] != "succeeded" || job["kind"] != "render" {
		t.Fatalf("%v", job)
	}
	if r = report(obj{"file": "final.mp4"}); r["passed"] != true {
		t.Errorf("final: %v", r)
	}

	c.fails("not_found", "media_transcribe", obj{"asset": "nope"})
	c.fails("unsupported", "media_transcribe", obj{"asset": "a.mp4", "model": "medium"})
	c.fails("forbidden", "contact_sheet", obj{"output": filepath.Join(t.TempDir(), "x.jpg")})
	c.fails("forbidden", "contact_sheet", obj{"framesDir": "../out"})
	c.fails("forbidden", "contact_sheet", obj{"asset": filepath.Join(t.TempDir(), "x.mp4")})
	if j := c.call("render_check", obj{"file": "../x.mp4"}); j["state"] != "failed" || j["error"].(obj)["code"] != "forbidden" {
		t.Errorf("%v", j)
	}
}
