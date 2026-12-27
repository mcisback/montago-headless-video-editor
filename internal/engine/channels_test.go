package engine

import "testing"

func TestChannels(t *testing.T) {
	t.Parallel()
	r := newRig(t, "30")
	r.ffmpeg("-f", "lavfi", "-i", "aevalsrc='0.4*sin(2*PI*440*t)|0.1*sin(2*PI*440*t)':s=48000:d=1", "-c:a", "pcm_f32le", "s.wav")
	r.do("media_import", MediaImportArgs{Paths: []string{"s.wav"}})
	r.do("track_add", TrackAddArgs{Type: "audio"})
	r.do("clip_add", ClipAddArgs{Asset: "s.wav", Track: "A1", ID: "s"})
	r.do("effect_add", EffectAddArgs{Clip: "s", Type: "channels", ID: "ch"})
	for use, want := range map[string][2]float64{"left": {0.4, 0.4}, "right": {0.1, 0.1}, "swap": {0.1, 0.4}, "mono": {0.25, 0.25}} {
		r.do("effect_update", EffectUpdateArgs{Effect: "ch", Params: map[string]any{"use": use}})
		var top [2]float64
		for _, s := range r.samples(r.render("", "")) {
			top[0], top[1] = max(top[0], float64(s[0])), max(top[1], float64(s[1]))
		}
		near(t, use+" left", top[0], want[0], 0.002)
		near(t, use+" right", top[1], want[1], 0.002)
	}
}
