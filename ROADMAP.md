# Roadmap

Checked against the source and the tests on 2026-12-26.

- `[x]` works and is covered by tests
- `[~]` works in part; the line says what is missing
- `[ ]` not built. Commands reserved for these fail with `unsupported`

Limits of finished features are in [docs/FEATURES.md](docs/FEATURES.md).

| Phase | State |
|---|---|
| 1 Core engine | Done |
| 2 Non-linear editing | Done |
| 3 MCP and automation | Done |
| 4 Professional features | **In progress**: keyframes, titles, captions and most of color done |
| 5 Advanced workflows | Not started |
| 6 AI-native production | Not started |

## Before a first release

- [ ] Choose a license; there is no `LICENSE` file
- [x] Module path `github.com/mcisback/montago-headless-video-editor`
- [x] CI passes on Linux, macOS and Windows for every push to `main`
- [ ] Performance benchmarks; there are none

## Phase 1: core engine

- [x] Versioned JSON project format, JSON Schema, validation, atomic writes
- [x] Rational time and frame-accurate rendering, including NTSC rates and variable-frame-rate sources
- [x] Import and inspection of video, audio and still images; relinking; missing and changed media detection
- [x] CLI with `--json`, `--dry-run`, `--project`, error codes and exit codes
- [x] FFmpeg backend behind a backend-neutral render plan
- [x] Video and audio rendering: H.264, H.265, AV1, VP9, ProRes, DNxHR, FFV1, WAV, FLAC, MP3

Left over from the specification:

- [ ] Image sequences as sources; for writing them see phase 4, media
- [ ] Alpha-channel export
- [ ] YAML project files
- [ ] Color space setting and user-defined render presets in the project
- [~] Schema migration: the version is enforced; there is no older version to migrate yet
- [~] Corrupt media detection: damage inside a file shows only when it is decoded

## Phase 2: non-linear editing

- [x] Any number of tracks; lock, hide, mute, solo
- [x] Add, move, duplicate, trim, split, insert, overwrite, ripple, roll, slip, slide
- [x] Linked clips, markers, gap detection and removal, constant speed
- [x] Compositing, crop, flip, blur, sharpen, chroma key, fades
- [x] Dissolve, dip, wipe, slide, zoom and iris transitions; audio crossfades
- [x] Mixing, gain, pan, fades, EQ, filters, compressor, noise reduction, loudness normalization
- [x] Undo, redo, transactions

Left over from the specification:

- [ ] Freeze frames, reverse playback, speed ramps
- [ ] Custom transitions
- [ ] Clip groups other than links; automatic audio/video sync

## Phase 3: MCP and automation

- [x] MCP over stdio and Streamable HTTP, confined to a workspace
- [x] Typed tools for every edit, plus resources and six workflow prompts
- [x] Background render jobs with progress and cancellation
- [x] Analysis: silence, loudness and true peak, scenes, black, freeze
- [x] Go SDK for projects, edits, analysis and rendering
- [x] Agent skill in `skills/montago`, for users to install

Left over from the specification:

- [~] SDK: titles, keyframes and captions only through the generic `Apply`; no effect or plugin registration
- [~] Failure recovery: interrupted renders are reported, not resumed
- [ ] Batch rendering and several output variants from one command
- [ ] Media quality inspection
- [ ] OpenTelemetry

## Phase 4: professional features

- [x] Keyframes: transform, color correction, blur, audio gain; linear, hold, eased, Bézier; copy
- [x] Titles: fonts, wrapping, alignment, outline, shadow, box, animation
- [x] Captions: SRT and WebVTT import and export, styling, several languages, burned in or embedded

Remaining, in this order:

1. Color
   - [x] 16-bit working format; 10-bit and 16-bit export
   - [x] LUTs, RGB curves, white balance, lift/gamma/gain wheels
   - [~] Color space conversion: PQ, HLG and BT.2020 sources to SDR; no HDR output, log or camera spaces
   - [x] Waveform, parade, histogram and vectorscope, with levels as numbers
2. Audio
   - [ ] Ducking and sidechain compression
   - [ ] Buses, channel mapping
   - [~] Limiting: only as the ceiling of loudness normalization, on sample peaks
3. Media and speed
   - [ ] Split a video into frames: extract images from a file into a directory, without a project.
         All frames, every Nth frame, a number per second, a range, or only scene changes; PNG or
         JPEG; optional size; names with frame numbers; a JSON list of files and their times
   - [ ] Render a sequence as numbered images
   - [ ] Proxies, thumbnails, contact sheets, waveforms
   - [ ] Hardware encoding and capability detection
4. Text
   - [ ] Shaping for Arabic, Hebrew, Indic, Thai and similar scripts
   - [ ] ASS import and export
   - [ ] Reusable graphic templates
5. Animation
   - [ ] Presets for entrances, exits and emphasis: fade, slide, zoom, pop, bounce, spin, shake, pulse
   - [ ] Slow zoom and pan (Ken Burns) as one operation
   - [ ] Text animation: typewriter, by word, by line; word-highlighted captions
   - [ ] Keyframes on the remaining parameters
   - [ ] Bounce, elastic and overshoot easing; movement along a path
   - [ ] Sub-pixel movement; size and position now move in whole pixels
   - [ ] Motion blur for animated movement
6. Video effects
   - [ ] Compositing: blend modes, masks with feathering, custom anchor point
   - [ ] Frame styling: drop shadow, border, rounded corners
   - [ ] Looks: vignette, film grain, glow, black and white, sepia, duotone
   - [ ] Stylized: glitch, RGB split, pixelate, mosaic, scan lines, mirror
   - [ ] Blurs: directional, radial, zoom; blur or pixelate a region, such as a face or number plate
   - [ ] Repair: video noise reduction, lens correction, deinterlacing
   - [ ] Effect presets: save and reuse a stack of effects

## Phase 5: advanced workflows

- [ ] Nested sequences
- [ ] Multicam editing
- [ ] Stabilization, motion tracking
- [ ] OpenTimelineIO
- [ ] Plugins: portable mechanism for effects, transitions, analyzers, importers and exporters
- [ ] Render cache, then segmented and distributed rendering
- [ ] Shot matching

## Phase 6: AI-native production

- [ ] Provider registry, capability contracts, credentials
- [ ] Budgets, cost estimates and approval thresholds (**before the first paid provider**)
- [ ] Persistent jobs with polling, retry and recovery after a restart
- [ ] Provenance for generated assets
- [ ] Transcription, local and hosted; subtitles from speech; transcript-driven editing
- [ ] Speech synthesis, starting with ElevenLabs; authorized voice cloning
- [ ] Sound effects, music, beat detection
- [ ] Image and video generation
- [ ] Declarative production workflows
- [ ] The whole flow through MCP

Providers are added only through documented official APIs, checked at the time of
writing. Suno and Udio in particular may have none available.
