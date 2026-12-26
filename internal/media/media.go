// Package media probes and analyses source files.
package media

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math/big"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/mcisback/montago-headless-video-editor/internal/errs"
	"github.com/mcisback/montago-headless-video-editor/internal/ffmpeg"
	"github.com/mcisback/montago-headless-video-editor/internal/project"
	"github.com/mcisback/montago-headless-video-editor/internal/rational"
)

// Formats that make FFmpeg open other files or URLs named inside the media.
var refused = []string{"hls", "applehttp", "dash", "concat", "concatf", "sdp", "imf", "ffmetadata", "webm_dash_manifest"}

type probeOut struct {
	Format struct {
		Name     string `json:"format_name"`
		Duration string `json:"duration"`
		Start    string `json:"start_time"`
	} `json:"format"`
	Streams []struct {
		Index      int    `json:"index"`
		Type       string `json:"codec_type"`
		Codec      string `json:"codec_name"`
		Width      int    `json:"width"`
		Height     int    `json:"height"`
		SAR        string `json:"sample_aspect_ratio"`
		PixFmt     string `json:"pix_fmt"`
		Bits       string `json:"bits_per_raw_sample"`
		ColorSpace string `json:"color_space"`
		Transfer   string `json:"color_transfer"`
		Primaries  string `json:"color_primaries"`
		RFrameRate string `json:"r_frame_rate"`
		AvgRate    string `json:"avg_frame_rate"`
		SampleRate string `json:"sample_rate"`
		Channels   int    `json:"channels"`
		Duration   string `json:"duration"`
		Start      string `json:"start_time"`
		Disp       struct {
			AttachedPic int `json:"attached_pic"`
		} `json:"disposition"`
		SideData []struct {
			Rotation float64 `json:"rotation"`
		} `json:"side_data_list"`
	} `json:"streams"`
}

func decimal(s string) *big.Rat {
	r, ok := new(big.Rat).SetString(s)
	if !ok || strings.ContainsAny(s, "eE") {
		return nil
	}
	return r
}

func rate(s string) *rational.Rational {
	n, d, ok := strings.Cut(s, "/")
	a, err1 := strconv.ParseInt(n, 10, 64)
	b, err2 := strconv.ParseInt(d, 10, 64)
	if !ok || err1 != nil || err2 != nil || a <= 0 || b <= 0 {
		return nil
	}
	return &rational.Rational{Num: a, Den: b}
}

var highBit = regexp.MustCompile(`(9|10|12|14|16)(le|be)$|^p0(10|12|16)`)

// Probe inspects a file and returns its metadata and asset type.
func Probe(ctx context.Context, t *ffmpeg.Tools, path string) (*project.MediaInfo, string, error) {
	st, err := os.Stat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, "", errs.New(errs.NotFound, "media file %s does not exist", path)
	} else if err != nil {
		return nil, "", err
	}
	if !st.Mode().IsRegular() {
		return nil, "", errs.New(errs.Media, "%s is not a regular file", path)
	}
	var out bytes.Buffer
	args := append([]string{"-v", "error", "-show_format", "-show_streams", "-of", "json"}, ffmpeg.Input(path)...)
	if err := ffmpeg.Exec(ctx, t.FFprobe, args, &out, nil); err != nil {
		if e := errs.From(err); e.Code == errs.Render {
			m := errs.New(errs.Media, "%s cannot be read as media", path)
			m.Details = e.Details
			return nil, "", m
		}
		return nil, "", err
	}
	var p probeOut
	if err := json.Unmarshal(out.Bytes(), &p); err != nil {
		return nil, "", errs.New(errs.Media, "unexpected ffprobe output for %s: %s", path, err)
	}
	for _, f := range strings.Split(p.Format.Name, ",") {
		if slices.Contains(refused, f) {
			return nil, "", errs.New(errs.Forbidden, "%s is a playlist (%s), which may refer to other files or URLs", path, f)
		}
	}
	info := &project.MediaInfo{Format: p.Format.Name}
	dur := decimal(p.Format.Duration)
	start := decimal(p.Format.Start)
	var vdur *big.Rat
	for _, s := range p.Streams {
		switch {
		case s.Type == "video" && info.Video == nil && s.Disp.AttachedPic == 0 && s.Width > 0 && s.Height > 0:
			v := &project.VideoStream{Index: s.Index, Codec: s.Codec, Width: s.Width, Height: s.Height, PixelFormat: s.PixFmt, BitDepth: 8,
				ColorSpace: known(s.ColorSpace), Transfer: known(s.Transfer), Primaries: known(s.Primaries), FrameRate: rate(s.AvgRate)}
			if n, err := strconv.Atoi(s.Bits); err == nil && n > 0 {
				v.BitDepth = n
			} else if m := highBit.FindStringSubmatch(s.PixFmt); m != nil {
				if v.BitDepth, _ = strconv.Atoi(m[1] + m[3]); v.BitDepth == 0 {
					v.BitDepth = 10
				}
			}
			if sar := rate(strings.Replace(s.SAR, ":", "/", 1)); sar != nil && sar.Num != sar.Den {
				v.Width = int(max(1, rational.Round(rational.Mul(rational.Int(int64(s.Width)), sar.Rat()))))
			}
			for _, sd := range s.SideData {
				if r := int(sd.Rotation) % 180; r == 90 || r == -90 {
					v.Width, v.Height = v.Height, v.Width
				}
			}
			if r, a := rate(s.RFrameRate), rate(s.AvgRate); r != nil && a != nil {
				q := r.Float() / a.Float()
				v.VariableRate = q > 1.01 || q < 0.99
			}
			info.Video = v
			info.Origin = origin(decimal(s.Start), start, v.FrameRate)
			if d := decimal(s.Duration); d != nil && d.Sign() > 0 {
				vdur = d
				if b := decimal(s.Start); b != nil && start != nil {
					vdur = rational.Add(d, rational.Sub(b, start))
				}
			}
		case s.Type == "audio" && info.Audio == nil:
			sr, _ := strconv.Atoi(s.SampleRate)
			if sr > 0 && s.Channels > 0 {
				info.Audio = &project.AudioStream{Index: s.Index, Codec: s.Codec, SampleRate: sr, Channels: s.Channels}
			}
		}
	}
	if info.Fingerprint, err = Fingerprint(path); err != nil {
		return nil, "", err
	}
	typ := project.Audio
	switch {
	case info.Video == nil && info.Audio == nil:
		return nil, "", errs.New(errs.Media, "%s has no video or audio stream", path)
	case info.Video != nil && (strings.HasSuffix(p.Format.Name, "_pipe") || strings.HasPrefix(p.Format.Name, "image2")):
		info.Video.FrameRate, info.Video.VariableRate = nil, false
		return info, project.Image, nil
	case info.Video != nil:
		typ = project.Video
		// Audio padding at the end of a file must not count as picture.
		if vdur != nil {
			dur = vdur
			if info.Origin != nil {
				dur = rational.Sub(dur, info.Origin)
			}
		}
	}
	if dur == nil || dur.Sign() <= 0 {
		return nil, "", errs.New(errs.Media, "the duration of %s is unknown; the file may be incomplete", path).
			WithHint("remux it with ffmpeg -i in -c copy out.mkv")
	}
	r, err := rational.FromRat(dur)
	if err != nil {
		return nil, "", err
	}
	info.Duration = &r
	return info, typ, nil
}

// origin returns where source time 0 must lie for pictures to start on whole
// frames. Sound often starts a few milliseconds before the picture, because of
// encoder delay. FFmpeg counts from the first of them, which puts every frame just
// after its place, where the one before it would be shown instead. Whole frames of
// delay are kept: such a picture does start later.
func origin(video, file *big.Rat, fps *rational.Rational) *big.Rat {
	if video == nil || file == nil || fps == nil {
		return nil
	}
	late := rational.Sub(video, file)
	if late.Sign() <= 0 {
		return nil
	}
	frame := rational.Quo(rational.Int(1), fps.Rat())
	part := rational.Sub(late, rational.Mul(rational.Int(rational.Floor(rational.Quo(late, frame))), frame))
	// Containers round times to milliseconds.
	ms := big.NewRat(1, 1000)
	if part.Cmp(ms) <= 0 || rational.Sub(frame, part).Cmp(ms) <= 0 {
		return nil
	}
	return part
}

func known(s string) string {
	if s == "unknown" || s == "reserved" {
		return ""
	}
	return s
}

// Fingerprint identifies content cheaply: size plus the first and last MiB.
func Fingerprint(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return "", err
	}
	size := st.Size()
	h := sha256.New()
	fmt.Fprintf(h, "%d\n", size)
	const mib = 1 << 20
	if _, err := io.Copy(h, io.LimitReader(f, mib)); err != nil {
		return "", err
	}
	if size > mib {
		if _, err := f.Seek(max(mib, size-mib), io.SeekStart); err != nil {
			return "", err
		}
		if _, err := io.Copy(h, f); err != nil {
			return "", err
		}
	}
	return "quick-sha256:" + hex.EncodeToString(h.Sum(nil)), nil
}

// Range is a detected span in source frames at the project frame rate, usable
// directly as clip in and out points.
type Range struct {
	StartFrames int64   `json:"startFrames"`
	EndFrames   int64   `json:"endFrames"`
	StartSec    float64 `json:"startSeconds"`
	EndSec      float64 `json:"endSeconds"`
}

type Scene struct {
	Frame int64   `json:"frame"`
	Sec   float64 `json:"seconds"`
	Score float64 `json:"score"`
}

type LoudnessResult struct {
	IntegratedLufs *float64 `json:"integratedLufs"` // null for silence
	RangeLu        float64  `json:"rangeLu"`
	TruePeakDb     *float64 `json:"truePeakDb"`
}

type Analysis struct {
	Silence  []Range         `json:"silence,omitempty"`
	Black    []Range         `json:"black,omitempty"`
	Freeze   []Range         `json:"freeze,omitempty"`
	Scenes   []Scene         `json:"scenes,omitempty"`
	Loudness *LoudnessResult `json:"loudness,omitempty"`
}

type AnalyzeOptions struct {
	Kinds      []string
	SilenceDb  float64 // threshold, dBFS
	MinSeconds float64 // minimum length of silence, black and freeze ranges
	SceneScore float64 // 0..1
}

var Kinds = []string{"silence", "loudness", "scenes", "black", "freeze"}

var (
	silenceRE = regexp.MustCompile(`silence_(start|end): (-?[0-9.]+)`)
	blackRE   = regexp.MustCompile(`black_start:([0-9.]+) black_end:([0-9.]+)`)
	freezeRE  = regexp.MustCompile(`freeze_(start|end): ([0-9.]+)`)
	sceneRE   = regexp.MustCompile(`pts_time:([0-9.]+)\s+lavfi\.scene_score=([0-9.]+)`)
)

// Analyze decodes the file once per stream type and collects the requested results.
func Analyze(ctx context.Context, t *ffmpeg.Tools, path string, info *project.MediaInfo, fps rational.Rational, o AnalyzeOptions) (*Analysis, error) {
	want := map[string]bool{}
	for _, k := range o.Kinds {
		if !slices.Contains(Kinds, k) {
			return nil, errs.New(errs.Usage, "unknown analysis %q", k).WithHint("available: %s", strings.Join(Kinds, ", "))
		}
		if audio := k == "silence" || k == "loudness"; audio && info.Audio == nil || !audio && info.Video == nil {
			return nil, errs.New(errs.Validation, "analysis %q does not apply: the file has no such stream", k)
		}
		want[k] = true
	}
	var af, vf []string
	if want["silence"] {
		af = append(af, fmt.Sprintf("silencedetect=noise=%gdB:d=%g", o.SilenceDb, o.MinSeconds))
	}
	if want["loudness"] {
		af = append(af, "ebur128=peak=true:framelog=quiet")
	}
	if want["black"] {
		vf = append(vf, fmt.Sprintf("blackdetect=d=%g", o.MinSeconds))
	}
	if want["freeze"] {
		vf = append(vf, fmt.Sprintf("freezedetect=d=%g", o.MinSeconds))
	}
	if want["scenes"] { // last, because it drops frames
		vf = append(vf, fmt.Sprintf("select='gt(scene,%g)'", o.SceneScore), "metadata=print:key=lavfi.scene_score:file=-")
	}
	res := &Analysis{}
	run := func(stream int, flag string, filters []string) (stdout, stderr string, err error) {
		var out, log bytes.Buffer
		args := append(ffmpeg.Base("info"), ffmpeg.Input(path)...)
		args = append(args, "-map", fmt.Sprintf("0:%d", stream), flag, strings.Join(filters, ","), "-f", "null", "-")
		err = ffmpeg.Exec(ctx, t.FFmpeg, args, &out, &log)
		return out.String(), log.String(), err
	}
	total, zero := 0.0, 0.0
	if info.Duration != nil {
		total = info.Duration.Float()
	}
	if info.Origin != nil {
		zero, _ = info.Origin.Float64()
	}
	sec := func(s string) float64 {
		v, _ := strconv.ParseFloat(s, 64)
		return max(0, v-zero)
	}
	ranges := func(re *regexp.Regexp, s string) []Range {
		out := []Range{}
		for _, m := range re.FindAllStringSubmatch(s, -1) {
			v := sec(m[2])
			if m[1] == "start" {
				out = append(out, NewRange(v, total, fps))
			} else if len(out) > 0 {
				out[len(out)-1] = NewRange(out[len(out)-1].StartSec, v, fps)
			}
		}
		return out
	}
	if len(af) > 0 {
		_, s, err := run(info.Audio.Index, "-af", af)
		if err != nil {
			return nil, err
		}
		if want["silence"] {
			res.Silence = ranges(silenceRE, s)
		}
		if want["loudness"] {
			res.Loudness = ParseLoudness(s)
		}
	}
	if len(vf) > 0 {
		printed, s, err := run(info.Video.Index, "-vf", vf)
		if err != nil {
			return nil, err
		}
		if want["freeze"] {
			res.Freeze = ranges(freezeRE, s)
		}
		for _, m := range blackRE.FindAllStringSubmatch(s, -1) {
			res.Black = append(res.Black, NewRange(sec(m[1]), sec(m[2]), fps))
		}
		for _, m := range sceneRE.FindAllStringSubmatch(printed, -1) {
			a := sec(m[1])
			b, _ := strconv.ParseFloat(m[2], 64)
			res.Scenes = append(res.Scenes, Scene{NewRange(a, a, fps).StartFrames, a, b})
		}
	}
	return res, nil
}

// NewRange converts measured seconds to frames.
func NewRange(a, b float64, fps rational.Rational) Range {
	f := func(x float64) int64 {
		return rational.Round(rational.Mul(new(big.Rat).SetFloat64(x), fps.Rat()))
	}
	return Range{f(a), f(b), a, b}
}

var (
	lufsRE = regexp.MustCompile(`I:\s+(-?[0-9.]+) LUFS`)
	lraRE  = regexp.MustCompile(`LRA:\s+(-?[0-9.]+) LU`)
	peakRE = regexp.MustCompile(`Peak:\s+(-?[0-9.]+|-inf) dBFS`)
)

// ParseLoudness reads the summary printed by the ebur128 filter.
func ParseLoudness(s string) *LoudnessResult {
	r := &LoudnessResult{}
	if m := lufsRE.FindStringSubmatch(s); m != nil {
		if v, err := strconv.ParseFloat(m[1], 64); err == nil && v > -70 {
			r.IntegratedLufs = &v
		}
	}
	if m := lraRE.FindStringSubmatch(s); m != nil {
		r.RangeLu, _ = strconv.ParseFloat(m[1], 64)
	}
	if m := peakRE.FindStringSubmatch(s); m != nil && m[1] != "-inf" {
		if v, err := strconv.ParseFloat(m[1], 64); err == nil {
			r.TruePeakDb = &v
		}
	}
	return r
}
