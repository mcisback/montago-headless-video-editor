package render

import (
	"slices"
	"strings"
)

// Preset is a named set of output settings.
type Preset struct {
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Extensions  []string `json:"extensions"`
	// Width and Height are the output size; 0 keeps the project size.
	Width        int    `json:"width,omitempty"`
	Height       int    `json:"height,omitempty"`
	VideoEncoder string `json:"videoEncoder,omitempty"`
	PixelFormat  string `json:"pixelFormat,omitempty"`
	AudioEncoder string `json:"audioEncoder,omitempty"`

	crf        string // default quality, empty if the encoder has no CRF mode
	audioRate  string // default bitrate, empty for lossless
	videoFlags []string
	muxFlags   []string
}

var mp4Flags = []string{"-movflags", "+faststart"}

var presets = []Preset{
	{Name: "h264", Description: "H.264/AAC at project size (default)", Extensions: []string{"mp4", "mov", "mkv"}, VideoEncoder: "libx264", PixelFormat: "yuv420p", AudioEncoder: "aac", crf: "18", audioRate: "256k", videoFlags: []string{"-preset", "medium"}, muxFlags: mp4Flags},
	{Name: "youtube-1080p", Description: "H.264/AAC, 1920x1080", Extensions: []string{"mp4"}, Width: 1920, Height: 1080, VideoEncoder: "libx264", PixelFormat: "yuv420p", AudioEncoder: "aac", crf: "18", audioRate: "384k", videoFlags: []string{"-preset", "slow", "-profile:v", "high"}, muxFlags: mp4Flags},
	{Name: "vertical-1080p", Description: "H.264/AAC, 1080x1920", Extensions: []string{"mp4"}, Width: 1080, Height: 1920, VideoEncoder: "libx264", PixelFormat: "yuv420p", AudioEncoder: "aac", crf: "18", audioRate: "256k", videoFlags: []string{"-preset", "medium", "-profile:v", "high"}, muxFlags: mp4Flags},
	{Name: "draft", Description: "Fast, low quality H.264 for review", Extensions: []string{"mp4", "mov", "mkv"}, VideoEncoder: "libx264", PixelFormat: "yuv420p", AudioEncoder: "aac", crf: "28", audioRate: "128k", videoFlags: []string{"-preset", "ultrafast"}, muxFlags: mp4Flags},
	{Name: "h265", Description: "H.265/AAC at project size", Extensions: []string{"mp4", "mov", "mkv"}, VideoEncoder: "libx265", PixelFormat: "yuv420p", AudioEncoder: "aac", crf: "20", audioRate: "256k", videoFlags: []string{"-tag:v", "hvc1", "-x265-params", "log-level=error"}, muxFlags: mp4Flags},
	{Name: "h265-10bit", Description: "10-bit H.265/AAC at project size, for smooth gradients", Extensions: []string{"mp4", "mov", "mkv"}, VideoEncoder: "libx265", PixelFormat: "yuv420p10le", AudioEncoder: "aac", crf: "20", audioRate: "256k", videoFlags: []string{"-tag:v", "hvc1", "-x265-params", "log-level=error"}, muxFlags: mp4Flags},
	{Name: "av1", Description: "AV1 (SVT)/Opus", Extensions: []string{"mp4", "mkv", "webm"}, VideoEncoder: "libsvtav1", PixelFormat: "yuv420p", AudioEncoder: "libopus", crf: "28", audioRate: "160k", videoFlags: []string{"-preset", "6"}},
	{Name: "webm", Description: "VP9/Opus", Extensions: []string{"webm", "mkv"}, VideoEncoder: "libvpx-vp9", PixelFormat: "yuv420p", AudioEncoder: "libopus", crf: "28", audioRate: "160k", videoFlags: []string{"-b:v", "0", "-row-mt", "1"}},
	{Name: "prores", Description: "ProRes 422 HQ/PCM", Extensions: []string{"mov"}, VideoEncoder: "prores_ks", PixelFormat: "yuv422p10le", AudioEncoder: "pcm_s24le", videoFlags: []string{"-profile:v", "3", "-vendor", "apl0"}},
	{Name: "dnxhr", Description: "DNxHR HQ/PCM", Extensions: []string{"mov", "mxf"}, VideoEncoder: "dnxhd", PixelFormat: "yuv422p", AudioEncoder: "pcm_s16le", videoFlags: []string{"-profile:v", "dnxhr_hq"}},
	{Name: "dnxhr-hqx", Description: "10-bit DNxHR HQX/PCM", Extensions: []string{"mov", "mxf"}, VideoEncoder: "dnxhd", PixelFormat: "yuv422p10le", AudioEncoder: "pcm_s24le", videoFlags: []string{"-profile:v", "dnxhr_hqx"}},
	{Name: "lossless", Description: "FFV1/FLAC RGB master, 16-bit", Extensions: []string{"mkv"}, VideoEncoder: "ffv1", PixelFormat: "rgb48le", AudioEncoder: "flac"},
	{Name: "wav", Description: "Audio only, 24-bit PCM", Extensions: []string{"wav"}, AudioEncoder: "pcm_s24le"},
	{Name: "flac", Description: "Audio only, FLAC", Extensions: []string{"flac"}, AudioEncoder: "flac"},
	{Name: "mp3", Description: "Audio only, MP3", Extensions: []string{"mp3"}, AudioEncoder: "libmp3lame", audioRate: "320k"},
	{Name: "png", Description: "A single frame", Extensions: []string{"png"}, VideoEncoder: "png", PixelFormat: "rgb24", muxFlags: []string{"-f", "image2", "-update", "1"}},
}

func Presets() []Preset { return slices.Clone(presets) }

func presetNames() string {
	var n []string
	for _, p := range presets {
		n = append(n, p.Name)
	}
	return strings.Join(n, ", ")
}

// defaultPreset picks by file extension.
func defaultPreset(ext string) string {
	switch ext {
	case "webm":
		return "webm"
	case "wav", "flac", "mp3", "png":
		return ext
	case "mxf":
		return "dnxhr"
	}
	return "h264"
}
