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
| 5 Advanced workflows | Started: segmented rendering |
| 6 Production with external media services | Started: local transcription, providers, talking actors |

## Order of work

Montago is an editor that agents operate. It will not contain a language model, planner
or interpreter of instructions ([architecture](ARCHITECTURE.md), D13).

The phases below group features; this is the order in which they are built. The audit of
2026-12-26 found that an agent could edit but could not see or hear the result, so that
came first.

| | Slice | State |
|---|---|---|
| 1 | Media intelligence and previews | **In progress**: contact sheets, cached analysis and technical checks done; proxies, waveforms, text recognition missing |
| 2 | Speech recognition and transcript-driven editing | **In progress**: local recognition, cutting by words and silence, captions done; speakers and hosted recognition missing |
| 3 | Provider system and virtual actors | **Alpha**: registry, permissions, actors and talking footage done; body movement, scenes and voice creation missing |
| 4 | Automatic mixing | **Done**: ducking, true-peak limiting and buses |
| 5 | Motion graphics and nested sequences | **In progress**: animation presets done; text animation and nested sequences missing |
| 6 | More high-level edits: revision preconditions, checkpoints, change summaries | |
| 7 | Production workflows: manifests, templates, variants, configurable checks | |
| 8 | Advanced features and performance: render cache, tracking, interchange | |

Found by the audit and by real use, and fixed:

- [x] Sequences with a few hundred clips failed to render
- [x] Cuts at speeds that are not whole could reach one frame past the end of the source
- [x] Every clip was open at once, so 20 to 50 clips of a 4K file could exhaust the memory
- [x] With some FFmpeg versions, files whose sound starts before the picture showed each
      frame one late

## Before a first release

- [x] License: Apache 2.0
- [ ] Ship the licenses of the Go modules with prebuilt binaries and Docker images
- [x] Module path `github.com/mcisback/montago-headless-video-editor`
- [x] CI passes on Linux, macOS and Windows for every push to `main`
- [ ] Performance benchmarks; time and memory have only been measured by hand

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
- [~] Media quality inspection: edits and exports are checked with `render check`; sources are not scored
- [ ] Expected revision as a precondition for edits, named checkpoints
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
   - [x] Ducking: music goes down under a voice, as keyframes that can be changed
   - [ ] Sidechain compression
   - [x] Buses with effects, gain and mute; choosing or mixing the sides of a stereo sound
   - [ ] Sends, automation of a bus, mapping of more than two channels
   - [x] True-peak limiting, with loudness normalization or alone
3. Media and speed
   - [ ] Split a video into frames: extract images from a file into a directory, without a project.
         All frames, every Nth frame, a number per second, a range, or only scene changes; PNG or
         JPEG; optional size; names with frame numbers; a JSON list of files and their times
   - [ ] Render a sequence as numbered images
   - [x] Contact sheets of sources and timelines, also as separate frames
   - [ ] Proxies, audio waveforms
   - [ ] Hardware encoding and capability detection
4. Text
   - [ ] Shaping for Arabic, Hebrew, Indic, Thai and similar scripts
   - [ ] ASS import and export
   - [ ] Reusable graphic templates
5. Animation
   - [x] Presets for entrances, exits and emphasis: fade, slide, zoom, pop, bounce, spin, shake, pulse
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
- [x] Segmented rendering of large sequences, frame-identical to undivided renders
- [ ] Lower memory for many layers of 4K video that are visible at once
- [ ] Render cache, then parallel and distributed rendering
- [ ] Shot matching

## Phase 6: production with external media services

- [x] Provider registry with preferences by request, actor, project and user; credentials
      only from the environment
- [~] Spending: external services need the user's permission, and a request has a limit of
      characters; no prices or total budget
- [~] Persistent jobs: visible and cancelable from other processes; not resumed after a
      restart, but finished speech is reused
- [x] Provenance for generated assets
- [x] Actor libraries: versions, pictures, choosing people, permission record, packages
- [~] Talking actors: Ditto (tested by hand on Apple Silicon) and drawn mouth poses;
      recordings over a minute with Ditto are untested
- [ ] Lip sync for existing footage; measuring identity and lip sync
- [ ] Performances: full body, motion from a reference video, continuing a shot. Methods and
      plan: [research](docs/avatar/RESEARCH.md)
- [ ] Scenes: declarative shots, several actors, regenerating one shot
- [ ] Long productions: continuity between shots, resuming, worker limits by GPU
- [x] Local transcription with word times; captions from speech; cutting by words and silence
- [ ] Hosted transcription; speaker separation; correcting a transcript
- [ ] Text recognition in pictures
- [~] Speech synthesis: macOS voices, local programs and ElevenLabs; long texts in
      parts and authorized voice cloning missing
- [ ] Sound effects, music, beat detection
- [ ] Image and video generation
- [ ] Declarative production workflows
- [ ] The whole flow through MCP

Providers are added only through documented official APIs, checked at the time of
writing. Suno and Udio in particular may have none available.
