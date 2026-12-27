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
| | Nested sequences, YAML, color space setting, render presets in the project | Planned | |
| Media | Video, audio, still images; metadata; variable frame rate | Yes | VFR input is conformed by timestamp; sound that starts before the picture does not shift frames |
| | Changed or missing media detection | Yes | Damage inside a file shows up only when decoded |
| | Contact sheets of sources and timelines: even spacing, chosen positions or one per shot; frames as PNG files | Yes | Up to 48 frames each |
| | Splitting a video into image files, image sequences, audio waveforms, proxies | Planned | Positions can be exported with a contact sheet |
| Timeline | Add, remove, move, duplicate, trim, split, insert, overwrite, ripple, roll, slip, slide, gaps, markers | Yes | Ripple affects the clip's and its linked clips' tracks |
| | Cut time ranges, silence or spoken words from all tracks at once | Yes | Captions and markers follow; words need a transcript |
| | Lock, hide, mute, solo, linking | Yes | |
| | Constant speed 0.1-10x | Yes | Audio keeps pitch |
| | Speed ramps, reverse, freeze frames, multicam, automatic A/V sync, clip groups other than links | Planned | |
| Video | Fit, scale, position, rotation, opacity, crop, flip, blur, sharpen, chroma key, fades | Yes | |
| | Custom anchor point, blend modes, masks, shadows, borders, looks, stylized effects, region blur, denoise, lens correction, stabilization, tracking, presets | Planned | |
| Transitions | Dissolve, dips, wipes, slides, zoom, iris, audio crossfades | Yes | |
| | Custom transitions | Planned | |
| Keyframes | Transform, color correction, white balance, wheels, blur radius and audio gain; linear, hold, eased and Bézier; copy between clips | Yes | Animated size and position move in whole pixels |
| | Presets: fade, slide, zoom, pop, bounce, spin, shake, pulse | Yes | Written as keyframes, so they can be changed |
| | Other parameters, text animation, motion paths, motion blur | Planned | |
| Color | Exposure, contrast, brightness, gamma, saturation | Yes | 16-bit processing, BT.709 output; `h265-10bit`, `prores` and `dnxhr-hqx` export 10 bits, `lossless` 16 |
| | Sources above 8 bits | Yes | |
| | HDR sources (PQ, HLG) and BT.2020 | Yes | Converted to SDR BT.709 with highlights rolled off; mastering metadata is not used |
| | White balance, lift/gamma/gain wheels, curves, 1D and 3D `.cube` LUTs | Yes | Curves and LUTs cannot be animated |
| | Waveform, parade, vectorscope, histogram; levels and clipping as numbers | Yes | Per frame |
| | Log and camera color spaces, HDR output, shot matching | Planned | |
| Audio | Mixing, gain, pan, fades, EQ, filters, compressor, denoise | Yes | Stereo |
| | Loudness normalization | Yes | |
| | True-peak limiter, with or without normalization | Yes | Within 0.2 dB of the ceiling in tests, 0.4 dB for white noise; lossy encoding can add some |
| | Lowering music under a voice | Yes | Keyframes from the voice's level; run again after later edits |
| | Buses: several tracks with common effects, gain and mute | Yes | One level, no sends; no keyframes on a bus |
| | Left, right, swapped or mono from a stereo sound | Yes | |
| | Sidechain compression, sends, other channel mapping, surround | Planned | |
| Text | Image overlays, watermarks | Yes | |
| | Titles: font files, wrapping, alignment, outline, shadow, box, animation | Yes | Built-in font covers Latin, Greek, Cyrillic |
| | Scripts needing shaping or right-to-left layout (Arabic, Hebrew, Devanagari, Thai, ...) | Planned | Refused when burned in; embedded captions accept them |
| | Captions: SRT and WebVTT import and export, editing, styling, several language tracks, burned-in or embedded | Yes | Source styling and placement are dropped |
| | ASS, graphic templates | Planned | |
| | Captions from speech | Yes | Needs a transcript |
| Analysis | Silence, loudness, scenes, black, freeze | Yes | Cached until the file changes |
| | Speech recognition with word times | Partial | Local openai-whisper with an installed model; tests replace the recognizer with recorded results |
| | Technical check of an edit or export: gaps, black, frozen, silent, clipping, sync, text layout, reading speed | Yes | Does not judge the edit; thresholds are fixed |
| | Speaker separation, hosted transcription, text recognition, objects, semantic search, source quality scores | Planned | |
| Render | H.264, H.265, AV1, VP9, ProRes, DNxHR, FFV1, WAV, FLAC, MP3, PNG frame | Yes | Subject to the FFmpeg build |
| | Ranges, progress, cancellation, background jobs (MCP) | Yes | |
| | Sequences with hundreds of clips | Yes | Rendered in parts with identical frames; measured with 390 cuts. Few sources are open at a time: 48 clips of a 4K file take 2 GB |
| | Image sequences, alpha export, hardware encoding, caching, batch variants | Planned | |
| Interfaces | CLI, MCP (stdio, Streamable HTTP), Go SDK | Yes | SDK reaches titles, keyframes and captions through `Apply` |
| | SDK effect and plugin registration, OpenTimelineIO, OpenTelemetry | Planned | |
| Virtual actors (**alpha**) | Libraries of the project and the user, versions, pictures, choosing a person from a group picture, packages, permission record | Yes | Offline. Commands and formats of this group can still change |
| | Footage of an actor speaking a text or a recording, with provenance and reuse | Partial | One actor, one picture, head only. `mouth-poses` is tested with every change; Ditto was tested by hand on Apple Silicon, automatically only with a stand-in |
| | Speech synthesis | Partial | macOS voices, any local program, ElevenLabs. ElevenLabs was tried by hand with a real account; automatic tests use a stand-in |
| | Provider choice, permission for external services, limit per request | Yes | No total budget or prices |
| | Body movement, motion transfer, scenes, several actors in a picture, voice cloning | Planned | |
| Generation | Music, sound effects, pictures, video from text | Planned | |

Tested on macOS (arm64, FFmpeg 9.1) and Linux (Alpine arm64, FFmpeg 6.1), and by CI on
Linux, macOS and Windows.
