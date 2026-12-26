# Feature matrix

**Yes**: implemented and covered by tests. **Partial**: works with the stated
limits. **Planned**: absent; commands fail with `unsupported`.

| Area | Feature | State | Notes |
|---|---|---|---|
| Project | Create, inspect, validate, relative paths, atomic writes, undo, redo, transactions | Yes | |
| | Multiple sequences | Yes | |
| | Crash recovery | Partial | Edits are atomic and hand edits enter history; interrupted renders are reported, not resumed |
| | Media relinking | Yes | One asset at a time |
| | Schema migration | Partial | Version is enforced; no older version exists yet |
| | Nested sequences, YAML, color space setting | Planned | |
| Media | Video, audio, still images; metadata; variable frame rate | Yes | VFR input is conformed by timestamp |
| | Changed or missing media detection | Yes | Damage inside a file shows up only when decoded |
| | Image sequences, thumbnails, waveforms, proxies | Planned | |
| Timeline | Add, remove, move, duplicate, trim, split, insert, overwrite, ripple, roll, slip, slide, gaps, markers | Yes | Ripple affects the clip's and its linked clips' tracks |
| | Lock, hide, mute, solo, linking | Yes | |
| | Constant speed 0.1-10x | Yes | Audio keeps pitch |
| | Speed ramps, reverse, freeze frames, multicam, automatic A/V sync | Planned | |
| Video | Fit, scale, position, rotation, opacity, crop, flip, blur, sharpen, chroma key, fades | Yes | |
| | Custom anchor point, blend modes, masks, denoise, lens correction, stabilization, tracking, presets | Planned | |
| Transitions | Dissolve, dips, wipes, slides, zoom, iris, audio crossfades | Yes | |
| | Custom transitions | Planned | |
| Keyframes | All | Planned | |
| Color | Exposure, contrast, brightness, gamma, saturation | Yes | 8-bit BT.709 |
| | HDR and 10-bit sources | Partial | Render with a warning; HDR is not tone-mapped |
| | White balance, lift/gamma/gain, curves, LUTs, scopes, shot matching | Planned | |
| Audio | Mixing, gain, pan, fades, EQ, filters, compressor, denoise | Yes | Stereo |
| | Loudness normalization | Yes | Ceiling limits sample peaks, not true peaks |
| | Ducking, buses, channel mapping, surround | Planned | |
| Text | Image overlays, watermarks | Yes | |
| | Titles, captions, subtitles | Planned | |
| Analysis | Silence, loudness, scenes, black, freeze | Yes | |
| | Transcription, objects, semantic search | Planned | |
| Render | H.264, H.265, AV1, VP9, ProRes, DNxHR, FFV1, WAV, FLAC, MP3, PNG frame | Yes | Subject to the FFmpeg build |
| | Ranges, progress, cancellation, background jobs (MCP) | Yes | |
| | Image sequences, alpha export, hardware encoding, caching, batch variants | Planned | |
| Interfaces | CLI, MCP (stdio, Streamable HTTP), Go SDK | Yes | |
| | SDK effect and plugin registration, OpenTimelineIO, OpenTelemetry | Planned | |
| AI | Everything in roadmap phase 6 | Planned | |

Tested on macOS (arm64, FFmpeg 9.1) and Linux (Alpine arm64, FFmpeg 6.1). Windows compiles but
has not been run; CI is configured to do so.
