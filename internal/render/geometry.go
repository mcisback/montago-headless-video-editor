package render

import (
	"bytes"
	"context"

	"github.com/mcisback/montago-headless-video-editor/internal/ffmpeg"
	"github.com/mcisback/montago-headless-video-editor/internal/media"
)

// MeasureMix measures the loudness of the mix before normalization. The peak may
// exceed 0 dBFS; an export without normalization clips there. It is nil if there
// is no sound.
func MeasureMix(ctx context.Context, t *ffmpeg.Tools, p *Plan) (*media.LoudnessResult, error) {
	if len(p.Audio) == 0 {
		return nil, nil
	}
	p, clean, err := p.premix(ctx, t)
	if err != nil {
		return nil, err
	}
	defer clean()
	inv := measureArgs(p)
	dir, args, done, err := workdir(t, &inv)
	if err != nil {
		return nil, err
	}
	defer done()
	var log bytes.Buffer
	if err := ffmpeg.ExecIn(ctx, dir, t.FFmpeg, args, nil, &log); err != nil {
		return nil, err
	}
	return media.ParseLoudness(log.String()), nil
}
