---
name: montago
description: Edit and render video from the command line with Montago, a headless non-linear editor. Use when asked to cut, trim, join, or assemble video or audio files; remove silence, filler words or spoken passages; transcribe speech and make captions from it; review footage with contact sheets; check an edit or export for technical problems; add transitions, titles, captions or subtitles, watermarks, music, fades, zooms or other animation; make a vertical or social version; register a virtual actor or avatar from a picture and make it speak; normalize loudness; or inspect, change or render a montago.json project. Prefer it over hand-written ffmpeg filter graphs for anything with more than one edit. Not for generating other media with AI or plain format conversion.
---

# Montago

Edits live in a project file (`montago.json`); source media is never modified.
Every edit is one undoable revision. FFmpeg is used underneath: do not write
filter graphs yourself.

If `montago` is not found, tell the user it needs FFmpeg and
`go install github.com/mcisback/montago-headless-video-editor/cmd/montago@latest`. Do not silently fall back to raw ffmpeg.
`montago doctor` shows what this machine can encode.

## Workflow

1. Look at the sources: `montago media inspect FILE --json`, and view
   `montago media contact-sheet FILE --output sheet.jpg`.
2. Create a project in a working folder, matching the main footage's size and rate
   unless the user wants something else.
3. Import, add tracks, then make the edits, preferably as one transaction.
4. Check: `montago render check`, correct what it finds, and view
   `montago timeline contact-sheet --shots --output review.jpg`.
5. Render, and report the output path and any warnings.

```bash
montago project init demo --resolution 1920x1080 --fps 30
montago media import a.mp4 b.mp4 music.wav
montago transaction apply edit.json
montago timeline inspect
montago render check
montago timeline contact-sheet --output review.jpg
montago render frame --at 3s --output check.png
montago render --output final.mp4
```

`edit.json` is applied entirely or not at all. Give clips an `id` so later
operations can refer to them:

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
  {"op": "clip_add", "args": {"asset": "music.wav", "track": "A2", "at": "0", "duration": "8s", "id": "bed"}},
  {"op": "effect_add", "args": {"clip": "bed", "type": "gain", "params": {"db": -12}}},
  {"op": "effect_add", "args": {"clip": "bed", "type": "audio-fade", "params": {"outFrames": 45}}},
  {"op": "audio_normalize", "args": {"targetLufs": -14}}
]
```

## Find exact names instead of guessing

`montago agent-instructions` prints a detailed guide and the full reference of the
installed version. Single lookups:

| Need | Command |
|---|---|
| Operations and argument schemas | `montago transaction ops --json` |
| Effects, parameters, ranges, what can be animated | `montago effect list` |
| Transitions, output presets | `montago transition list`, `montago render presets` |
| Flags of a command | `montago clip trim --help` |

Every operation is also a command: `clip_trim` is `montago clip trim`.

## Rules that prevent mistakes

- **Times need a unit:** `90f`, `1.5s`, `500ms`, `1m30s`, `00:01:30:00`. Only `0` may
  go without. Ends are exclusive.
- **Timeline or source:** `at` is a timeline position; `in` and `out` are positions in
  the source file. For keyframes, `at` counts from the clip's start.
- **Frame numbers are exact:** at the source's frame rate, `"in": "1500f"` starts with
  source frame 1500, counted from 0. Do not add offsets to compensate for the file.
- **Sound is separate:** a clip on a video track is picture only. Set `audioTrack` to
  add its sound as a linked clip; linked clips are then edited together.
- **Trimming** the head without `ripple` leaves a gap. Use `ripple` to close up.
- **Transitions** need touching clips with unused source beyond the cut: a centred 1s
  dissolve uses 0.5s past the first clip's out and 0.5s before the second's in. Clips
  using their whole source have none, so trim first, or use `alignment`.
- **Later video tracks are on top.** Put titles and logos on a higher track.
- **Logos:** `transform` with `"fit": "none"` keeps an image at its own size. `x`, `y`
  offset the centre from the picture's centre, in pixels; down is positive.
- **Captions come last:** they follow the `timeline remove-...` commands, but no other edit.
- **Undo** with `montago project undo` instead of rebuilding.

## Recipes

**Remove silence.** Place the recording with its sound, then
`montago timeline remove-silence --dry-run` lists the cuts; run it again without the flag.
Every track is cut, so everything stays in sync. Do it before adding music, or keep the
music whole with `--keep-tracks A2`.

**Edit by words.** `montago media transcribe talk.mp4` recognizes speech with the
installed Whisper, on this machine. `montago timeline transcript --words` shows what is
said and when. Then `montago timeline remove-words um uh --all`, or
`montago timeline remove-ranges 12s-15.5s`. If transcription is `unsupported`, tell the
user what is missing; never invent what is said.

**Music under speech.** `montago audio duck A2 --voice A1` lowers the music on A2 while
there is sound on A1. Do it near the end, and again after changing either track.

**Several voices, one sound.** `montago bus add A1 A2 --id voices`, then
`montago bus effect voices compressor`. Voice on one side only: `montago effect add CLIP
channels --params '{"use":"left"}'`.

**Captions.** After transcribing, `montago caption from-speech`; or
`montago caption import subs.srt --language en`. Then for example
`montago caption style caption_001 --position bottom --size 60`. `--mode embed` makes them
selectable instead of burned in. Read them through: recognition gets names wrong.

**Talking actor (alpha).** `montago avatar add oliver.png --name Oliver`, then
`montago avatar speak Oliver --audio voice.wav`, or `--text` with a voice. The footage
becomes an asset. Ask the user whether the person may be animated and record the answer
with `montago avatar update Oliver --likeness ...`; never assume it. `montago provider list`
shows what is ready. Only the user sets up providers or allows external services. Only
the head moves; for a conversation, make each line and cut between the actors.

**Check.** `montago render check` finds gaps, black, frozen or silent parts, clipping,
lost sync and unreadable text; `--file final.mp4` checks an export. `passed` means no
technical error, not that the edit is good: look at a contact sheet too.

**Vertical version.** Use a 1080x1920 project and give the footage a `transform` with
`"fit": "cover"`, moving `x` to keep the subject in frame. Check frames to choose it.

**Entrances and exits.** `montago animation add title pop`, or `slide --side left --when
both`; also `fade`, `zoom`, `bounce`, `spin`, and `shake` or `pulse --at 2s`. Add them after
placing and trimming the clip.

**Slow zoom.** Two `keyframe_add` on `scale`, for example 1 at `0` and 1.15 at the end,
the first with `"easing": "ease-in-out"`.

**Grading.** Work in this order, one effect each: `white-balance`, `color-correction` or
`color-wheels`, `curves`, then a `lut` with `{"file": "look.cube", "strength": 0.7}`.
Check with `montago render scope --at 3s --json`: `clippedPercent` and `crushedPercent`
show lost detail. Add `--kind parade --output scope.png` to look for a color cast.

## Output and errors

- `--json` prints one document to stdout: `{"ok": true, "data": ...}` or
  `{"ok": false, "error": {"code", "message", "hint"}}`. Follow the hint.
- Exit codes: 2 usage, 3 invalid edit, 4 not found, 5 conflict, 6 bad media, 7 render
  failed, 8 unsupported, 9 forbidden.
- Existing files are not replaced. Pass `--overwrite` only for files you made or the
  user agreed to replace.
- `unsupported` means the feature does not exist yet, such as proxies, speed ramps,
  reverse playback, nested sequences, or generating anything but speaking actors. Say so rather than faking it.
- Long render? Try a part first: `--from 10s --to 15s --preset draft`.
- Many cuts are fine, also from one 4K file. Do large renders one after another: each
  can take a few GB of memory.

If Montago is connected as an MCP server (`montago mcp serve --workspace DIR`), use its
tools instead of the shell: they have the same names as the operations.
`contact_sheet` and `render_export_frame` return images directly.
