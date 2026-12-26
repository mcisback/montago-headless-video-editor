package render

import (
	"testing"

	"github.com/mcisback/montago-headless-video-editor/internal/project"
)

func TestStretchesBoundMemory(t *testing.T) {
	plan := func(w, h, clips, tracks int) *Plan {
		p := &Plan{Frames: int64(clips * 10), Settings: project.Settings{Width: 1080, Height: 1920},
			Assets: []PlanAsset{{ID: "a", Media: &project.MediaInfo{Video: &project.VideoStream{Width: w, Height: h}}}}}
		for range tracks {
			for i := range clips {
				p.Layers = append(p.Layers, Layer{Start: int64(i * 10), Frames: 10, Clips: []ClipNode{{Asset: "a", Frames: 10}}})
			}
		}
		return p
	}
	for _, c := range []struct{ w, h, clips, tracks, most int }{
		{3840, 1634, 50, 1, 4}, {3840, 1634, 24, 2, 4}, {1920, 1080, 50, 1, 8}, {320, 180, 90, 1, 24},
		{3840, 1634, 20, 6, 6}, // more at once than the limit
	} {
		p := plan(c.w, c.h, c.clips, c.tracks)
		cuts := p.stretches()
		for i := range len(cuts) - 1 {
			if n := len(p.pictures(cuts[i], cuts[i+1]).Layers); n > c.most {
				t.Errorf("%+v: %d clips in one process", c, n)
			}
		}
	}
	// Long clips on many tracks are not opened again for every short one above them.
	p := plan(3840, 2160, 40, 1)
	for range 5 {
		p.Layers = append(p.Layers, Layer{Frames: 400, Clips: []ClipNode{{Asset: "a", Frames: 400}}})
	}
	if n := len(p.stretches()) - 1; n > 25 {
		t.Errorf("%d processes", n)
	}
}
