# Using Montago

You can edit and render video with `montago`, a command-line video editor. This
guide covers how to work with it. The reference after it lists every command,
operation, effect, transition and output preset of the installed version.

## Ground rules

- Do every edit with montago. Do not write FFmpeg filter graphs yourself.
- Do not guess names, flags or units. They are all in the reference below.
- Source media is never changed. Edits live in a project file, `montago.json`, and
  each one can be undone.
- Look at your work: export frames and view them before the final render.
- Do not use `--overwrite` on a file unless you made it or the user agreed.
- If montago answers `unsupported`, say so. Do not imitate the feature.
- There is no transcription and no AI generation. Never invent what is said in a
  recording: ask for a subtitle file or a transcript.
- Do not install or update montago or FFmpeg unless the user asks. If
  `montago doctor` fails, report what it says.

## Workflow

1. Check the installation, then look at every source.

```bash
montago doctor
montago media inspect a.mp4 --json
```

`media inspect` reports size, frame rate, duration, and whether there is sound.

2. Create a project in a working folder. Match the size and frame rate of the main
footage unless the user wants something else. Frame rates may be fractions, such as
`30000/1001`.

```bash
montago project init myvideo --resolution 1920x1080 --fps 30
montago media import a.mp4 b.mp4 music.wav
```

3. Write the edits to a file and apply them as one transaction. Either all of them
are applied, as one undo step, or none. `--dry-run` only checks them.

```bash
montago transaction apply edit.json --dry-run
montago transaction apply edit.json
```

4. Check the result: the structure first, then the picture.

```bash
montago project validate
montago timeline inspect
montago render frame --at 3s --output check.png
```

5. Render a short part to test it, then everything.

```bash
montago render --from 1s --to 3s --preset draft --output test.mp4
montago render --output final.mp4
```

6. Tell the user the output path, its duration, and any warnings.

## Concepts

**Time.** A time needs a unit: `90f` (frames), `1.5s`, `500ms`, `1m30s` or the
timecode `00:01:30:00`. Only `0` may go without. Times are rounded to project frames,
and ends are exclusive: a clip from `0` to `90f` shows frames 0 to 89.

**Three kinds of position.** `at` on clips, titles, captions and markers is a position
on the timeline. `in` and `out` are positions in the source file. `at` on keyframes
counts from the start of the clip.

**Projects** hold assets (imported files) and sequences (timelines). The first
sequence, `main`, is created when it is needed. Commands use `./montago.json` unless
you pass `--project FILE`.

**Ids.** Everything has an id, such as `clip_001`, `V1` or `fx_002`. Choose your own
with `"id"` when later operations in the same transaction refer to it. Assets can be
named by id or by file name. `montago timeline inspect --json` shows all ids.

**Tracks.** Video tracks are V1, V2, ... and later ones are drawn on top. Audio tracks
are A1, A2, ... and are mixed together. Clips on one track cannot overlap; `mode`
decides what happens on occupied time: `strict` fails, `overwrite` replaces, `insert`
pushes later clips back.

**Sound is separate.** A clip on a video track is picture only. Set `audioTrack` to
also place its sound, as a linked clip. Linked clips are moved, trimmed, split and
removed together. Audio effects belong on the audio clip, so to change the sound of a
clip, use the id of its linked clip.

**Trimming.** Without `ripple`, trimming the head of a clip leaves a gap. With
`ripple`, later clips close up. Ripple affects the tracks of the clip and its links.

**Transitions** join two touching clips and need unused source beyond the cut on both
sides: a centred 1 s dissolve uses 0.5 s after the first clip's out point and 0.5 s
before the second clip's in point. If a clip uses its whole source, trim it first, or
set `alignment` to `start` (uses only the first clip's spare footage) or `end`.

**Effects** apply in stack order; `transform` and `fade` always come last. For
`transform`, `x` and `y` move the picture's centre from the middle of the frame in
pixels, right and down being positive. `fit` is how the source fills the frame:
`contain` (whole picture, with bars), `cover` (fills, cropping), `stretch` or `none`
(original size, for logos).

**Keyframes** animate parameters marked "animatable". The value holds before the first
and after the last keyframe. A missing effect is added for you, so
`{"param": "opacity"}` works on any video clip.

**Titles** are clips with text, on a video track. **Captions** sit above all tracks and
do not move with clips, so add them when the cut is final.

## Examples

Each block is a complete `edit.json` for a new project in which `a.mp4`, `b.mp4`,
`music.wav` or `logo.png` were imported.

Two clips with sound, a dissolve, a title that fades in, and music:

```json
[
  {"op": "track_add", "args": {"type": "video"}},
  {"op": "track_add", "args": {"type": "video", "name": "titles"}},
  {"op": "track_add", "args": {"type": "audio"}},
  {"op": "track_add", "args": {"type": "audio", "name": "music"}},
  {"op": "clip_add", "args": {"asset": "a.mp4", "track": "V1", "audioTrack": "A1", "in": "1s", "out": "5s", "id": "one"}},
  {"op": "clip_add", "args": {"asset": "b.mp4", "track": "V1", "audioTrack": "A1", "in": "1s", "out": "5s", "id": "two"}},
  {"op": "transition_add", "args": {"from": "one", "to": "two", "type": "dissolve", "duration": "500ms"}},
  {"op": "title_add", "args": {"text": "Hello", "track": "V2", "at": "1s", "duration": "3s", "id": "title", "size": 120, "y": 300}},
  {"op": "keyframe_add", "args": {"clip": "title", "param": "opacity", "at": "0", "value": 0, "easing": "ease-out"}},
  {"op": "keyframe_add", "args": {"clip": "title", "param": "opacity", "at": "500ms", "value": 1}},
  {"op": "clip_add", "args": {"asset": "music.wav", "track": "A2", "at": "0", "duration": "8s", "id": "music"}},
  {"op": "effect_add", "args": {"clip": "music", "type": "gain", "params": {"db": -12}}},
  {"op": "effect_add", "args": {"clip": "music", "type": "audio-fade", "params": {"outFrames": 45}}},
  {"op": "audio_normalize", "args": {"targetLufs": -14}}
]
```

Remove silence. `montago media analyze a.mp4 --kinds silence --json` returns silent
ranges with `startFrames` and `endFrames`, which can be used as in and out points
(`"in": "115f"`). Add one clip for each part between them, keeping about 5 frames
around speech. Without `at`, clips line up one after the other. Here frames 60 to 120
were silent:

```json
[
  {"op": "track_add", "args": {"type": "video"}},
  {"op": "track_add", "args": {"type": "audio"}},
  {"op": "clip_add", "args": {"asset": "a.mp4", "track": "V1", "audioTrack": "A1", "in": "0", "out": "65f"}},
  {"op": "clip_add", "args": {"asset": "a.mp4", "track": "V1", "audioTrack": "A1", "in": "115f", "out": "180f"}}
]
```

Vertical version with a slow zoom. Create the project with `--resolution 1080x1920`.
Change `x` to keep the subject in the frame, and check frames to choose it:

```json
[
  {"op": "track_add", "args": {"type": "video"}},
  {"op": "track_add", "args": {"type": "audio"}},
  {"op": "clip_add", "args": {"asset": "a.mp4", "track": "V1", "audioTrack": "A1", "out": "4s", "id": "shot"}},
  {"op": "effect_add", "args": {"clip": "shot", "type": "transform", "params": {"fit": "cover", "x": 120}}},
  {"op": "keyframe_add", "args": {"clip": "shot", "param": "scale", "at": "0", "value": 1, "easing": "ease-in-out"}},
  {"op": "keyframe_add", "args": {"clip": "shot", "param": "scale", "at": "4s", "value": 1.15}}
]
```

A graded shot with a logo in the corner, picture-in-picture, and captions:

```json
[
  {"op": "track_add", "args": {"type": "video"}},
  {"op": "track_add", "args": {"type": "video"}},
  {"op": "track_add", "args": {"type": "video"}},
  {"op": "clip_add", "args": {"asset": "a.mp4", "track": "V1", "out": "5s", "id": "main"}},
  {"op": "effect_add", "args": {"clip": "main", "type": "white-balance", "params": {"temperature": 15}}},
  {"op": "effect_add", "args": {"clip": "main", "type": "curves", "params": {"master": "0,0 0.25,0.2 0.75,0.8 1,1"}}},
  {"op": "clip_add", "args": {"asset": "b.mp4", "track": "V2", "at": "1s", "out": "3s", "id": "inset"}},
  {"op": "effect_add", "args": {"clip": "inset", "type": "transform", "params": {"scale": 0.3, "x": 600, "y": 320}}},
  {"op": "clip_add", "args": {"asset": "logo.png", "track": "V3", "at": "0", "duration": "5s", "id": "logo"}},
  {"op": "effect_add", "args": {"clip": "logo", "type": "transform", "params": {"fit": "none", "x": -800, "y": -440, "opacity": 0.8}}},
  {"op": "caption_add", "args": {"start": "1s", "end": "3s", "text": "First line\nsecond line"}}
]
```

## Other tasks

Captions from a file. `burn` draws them, `embed` adds a selectable stream:

```bash
montago caption import subs.srt --language en
montago caption style caption_001 --position bottom --size 60
montago caption export --output subs.vtt
```

Change an existing project. Single commands do the same as operations: `clip_trim` is
`montago clip trim`:

```bash
montago clip trim clip_001 --in 2s --out 10s --ripple
montago clip split clip_001 --at 5s
montago clip move clip_001 --at 0 --mode insert
montago effect update fx_001 --params '{"exposure": 0.3}'
montago project undo
```

Grading. Work in this order, one effect each: `white-balance`, `color-correction` or
`color-wheels`, `curves`, `lut` (a `.cube` file). Then measure; `clippedPercent` and
`crushedPercent` show lost highlights and shadows, and a parade shows color casts:

```bash
montago render scope --at 3s --json
montago render scope --at 3s --kind parade --output parade.png
```

Find cuts, black, still pictures or loudness in a file:

```bash
montago media analyze a.mp4 --kinds scenes,black,freeze,loudness --json
```

Sound alone, or a preset chosen by name:

```bash
montago render --output mix.wav
montago render --preset h265-10bit --output final10.mp4
```

## Output and errors

Add `--json` to any command to get exactly one document on stdout:
`{"ok": true, "data": ...}` or `{"ok": false, "error": {"code", "message", "hint"}}`.
Progress and warnings go to stderr. Commands never ask questions.

Exit codes: 0 success, 1 internal error, 2 wrong usage, 3 invalid edit, 4 not found,
5 conflict, 6 unusable media, 7 render failed, 8 unsupported, 9 forbidden, 130 canceled.

| Problem | What to do |
|---|---|
| Time without unit | Write `2s` or `60f`, not `2` |
| Conflict when adding or moving a clip | The track is occupied there: leave out `at` to append, use another track, or set `mode` |
| Not enough source for a transition | Trim the clips to leave spare footage, shorten the transition, or set `alignment` |
| "only the picture was added" warning | Set `audioTrack` if you want the sound |
| Output already exists | Choose another name, or `--overwrite` if that is agreed |
| Missing or changed media | `montago media relink ASSET NEWPATH` |
| Text cannot be drawn | Give a `font` file that has the characters. Arabic, Hebrew, Indic, Thai and similar scripts are not supported |
| Preset unavailable | The FFmpeg build lacks the encoder: choose another from `montago doctor` |
| A wrong edit was saved | `montago project undo`; `montago project history` lists revisions |

HDR footage is converted to SDR. Output is SDR.
