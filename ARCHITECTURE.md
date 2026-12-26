# Architecture

```
 CLI (cobra)      MCP server      Go SDK (pkg/montago)
      \               |               /
       +------ internal/engine ------+     operations, transactions, history,
                      |                    path policy, render jobs
      +---------------+----------------+
      |               |                |
 internal/timeline  internal/project  internal/render
 pure edit algebra  format, schema,   plan (backend neutral)
                    validation, store   -> FFmpeg compiler
                                              |
                internal/effects        internal/ffmpeg, internal/media
                catalogue + params      process execution, probing, analysis
```

## Decisions

**D1. One operation registry.** Every edit is an `engine.Op`: a name, a typed
argument struct and a function. CLI flags, MCP input schemas, `transaction_apply`
and the SDK are derived from it, so the interfaces cannot drift apart.

**D2. Frames and rationals, never float seconds.** The timeline is counted in
integer frames of the project frame rate. Conversions use exact rational
arithmetic (`math/big`). Audio positions are integer samples:
`round(frame * sampleRate / fps)`.

**D3. Plan, then compile.** `render.BuildPlan` turns a sequence into a
deterministic, backend-neutral graph (sources -> clips -> transitions -> layers
-> composite; audio items -> mix -> master). `render.compile` lowers it to an
FFmpeg filter graph. The project format contains no FFmpeg concepts.

**D4. Source frame selection.** Timeline frame *k* shows the source frame on
screen at source time `sourceIn + k*speed` (the last one with PTS <= that time,
with 1 ms tolerance for container timestamp rounding). FFmpeg's default
nearest-rounding is not used because ties at 60->30 fps select the wrong frame.
Source time 0 is moved by less than a frame when the picture starts off the frame grid,
for sound and picture alike. Encoder delay makes sound start a few milliseconds early,
and only some FFmpeg versions count from there: without this, a project showed other
frames with FFmpeg 6.1 than with 9.1.

**D5. Compositing is 16-bit RGB with alpha, output is BT.709 SDR.** Effects use
only filters that keep alpha at this depth. Each track becomes one stream, with
transparent gaps, merged with `maskedmerge`, because `overlay` works in 8 bits.
This costs about 1.5 times the export time of 8-bit compositing and keeps graded
gradients smooth; there is one pipeline, not a fast and a precise one. PQ, HLG and
BT.2020 sources are converted to SDR first, so every effect sees the same kind of
picture; levels up to diffuse white (203 nits) are kept nearly as they are and
highlights to 1000 nits are compressed.

**D6. Snapshot history.** Each revision is a full JSON snapshot in
`.montago/<project>/history`. Project files are small, and snapshots make undo
work across processes and survive hand edits, which are detected by hash and
recorded as their own revision.

**D7. Processes, not shells.** FFmpeg is run directly with argument vectors.
Inputs are opened as `file:` URLs with a `file`-only protocol whitelist, and
playlist-like formats (HLS, DASH, concat) are rejected as media, so a media file cannot
make FFmpeg fetch URLs. MCP additionally confines every path, including asset
paths in the project file, to a workspace root after resolving symlinks.

**D8. Capabilities are detected.** Builds of FFmpeg differ (Homebrew's lacks
`drawtext` and `subtitles`). Required filters and encoders are checked before a
render starts. `montago doctor` prints the result.

**D9. Animation is evaluated in Go.** Curves are computed per frame and sent to
FFmpeg filters as timed commands, so every parameter shares one tested evaluator
and FFmpeg's expression language never sees project data. Audio gain is the
exception: it is flattened to linear pieces and evaluated every 32 samples.

**D10. Text is rasterized in Go.** Common FFmpeg builds lack `drawtext` and
`subtitles`. A title is a generated still, so effects, transitions and animation
apply unchanged. A caption track is one generated image stream however many cues it
has. Text that needs shaping is refused rather than drawn wrongly.

**D11. Color math lives in Go.** Curves, wheels and LUT blending are computed in
`internal/color` and handed to FFmpeg as lookup tables, so what a grade does is
defined and tested in one place. Animation swaps tables, which is ten times faster
than having FFmpeg evaluate expressions at 16 bits.

**D12. Dependencies.** cobra (CLI), the official MCP Go SDK, google/jsonschema-go
(argument schemas; already required by the MCP SDK) and santhosh-tekuri/jsonschema
(project schema with good error locations), golang.org/x/image (fonts). OpenTelemetry is deferred until
there is something to observe beyond logs.

**D13. An editor, not an agent.** Montago contains no language model, planner or
interpreter of natural language, and will not. Every operation has explicit arguments
and a defined result; the caller decides. External services may only process or produce
media, and a prompt for one is never read as an edit.

**D14. Speech recognition is a local process.** `internal/speech` runs the installed
Whisper command, like FFmpeg, and refuses to start if the model is not already there,
because Whisper would download it. Transcripts describe media, not edits, so they are
stored by content in `.montago/`; the project format did not change. Edits by words
become ordinary time ranges, so cutting has a single implementation in
`internal/timeline`.

**D15. Review what was rendered.** Contact sheets and `render check` use the real
renderer, and the text checks use its layout code, so they cannot disagree with an
export. The mix is measured in floating point: a file would hide how far it clips.

**D16. Large renders are divided.** FFmpeg opens every input with its own decoder
threads and failed at 390 clips. Long before that, memory runs
out: each open 4K clip takes 160 MB or more. The picture is rendered in stretches of at
most 24 clips, fewer for large pictures (about 8 in 1080p, 4 in 4K), by successive processes that pipe raw frames to one encoder; sound is first mixed in
groups of 64 to float files. Nothing is encoded twice and boundaries cannot be seen,
because frames do not depend on each other and a mix is a sum.

**D17. Generated footage is an asset.** `internal/actor` keeps libraries of characters and
`internal/provider` the programs that make media. Neither knows the timeline. The engine
joins them: speech, animation, encoding, checks, then one revision that adds the asset
with its origin. Providers write raw frames, so encoding and checking exist once.

**D18. The user decides what leaves the computer.** Permission for external services and
the commands of local programs are in the user's configuration only, because a project can
come from anyone. The first stated preference decides, and a failure never leads to
another provider. MCP clients can read this configuration but not change it.

**D19. Models are the user's.** The binary contains only a small worker for Ditto, run by
the user's Python. Nothing is downloaded. The worker replaces the face detection models,
whose license forbids commercial use, by MediaPipe.

**D20. Jobs are visible across processes.** A running job rewrites its record every two
seconds; a record that is not refreshed belongs to a dead process. Cancelling from
elsewhere leaves a file that the owner looks for. There is no daemon.

## Known limits

- Stretches are rendered one after another and are not cached: a small change renders
  everything again.
- Clips that are visible at the same time are open at the same time, so many layers of
  4K video still need much memory.
- `render check` renders the range it checks, so it takes about as long as a draft.
- Ripple edits affect the edited clip's track and those of its linked clips.
  Links knocked out of sync elsewhere are reported as warnings.
