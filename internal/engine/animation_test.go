package engine

import "testing"

func TestStillsExtendAtTheHead(t *testing.T) {
	t.Parallel()
	r := newRig(t, "30")
	r.ffmpeg("-f", "lavfi", "-i", "color=white:s=32x32", "-frames:v", "1", "i.png")
	r.do("media_import", MediaImportArgs{Paths: []string{"i.png"}})
	r.do("track_add", TrackAddArgs{Type: "video"})
	r.do("clip_add", ClipAddArgs{Asset: "i.png", Track: "V1", At: "20f", Duration: "20f"})
	v := r.do("clip_trim", ClipTrimArgs{Clip: "clip_001", In: "-10f"}).(ClipsResult).Clips[0]
	if v.Start != 10 || v.End != 40 {
		t.Errorf("%+v", v)
	}
}
