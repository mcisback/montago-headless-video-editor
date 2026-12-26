# Roadmap

Current state per feature: [docs/FEATURES.md](docs/FEATURES.md).

| Phase | Scope | State |
|---|---|---|
| 1 Core engine | Project format, validation, ingestion, rational time, timeline, CLI, FFmpeg backend | Done |
| 2 Non-linear editing | Tracks, compositing, clip and ripple edits, mixing, basic effects and transitions, undo | Done |
| 3 MCP and automation | MCP server, transactions, render jobs, Go SDK | Done |
| 4 Professional features | Keyframes, titles, captions, grading (curves, LUTs, wheels), ducking and buses, proxies, thumbnails and waveforms, hardware encoding | Next |
| 5 Advanced workflows | Nested sequences, multicam, tracking, stabilization, OpenTimelineIO, plugins, render cache, segmented and distributed rendering | Planned |
| 6 AI-native production | Provider registry, speech, transcription, music, image and video generation, budgets, provenance, workflows | Planned |

## Order within phase 4

1. **Keyframes.** Evaluated per frame in Go and sent to filters that accept
   run-time commands, so curves do not depend on FFmpeg expressions. Needs
   transform to composite by overlay position instead of static crop and pad.
2. **Titles and captions.** Text will be rasterized in Go: common FFmpeg builds
   lack `drawtext` and `subtitles`.
3. **Working format above 8 bits**, then LUTs, curves and HDR conversion.
4. **Proxies, thumbnails, waveforms, hardware encoders.**

## Phase 6 constraints

Providers are added only through documented official APIs, checked at the time of
writing. Suno and Udio in particular may have none available. Budgets and
approval thresholds come before the first paid provider.
