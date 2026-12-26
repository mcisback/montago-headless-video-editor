# Specification

Covers what is implemented. The formal project schema is
[schemas/project.v1.schema.json](schemas/project.v1.schema.json).

## Project file

- JSON, `schemaVersion` 1, two-space indent, fixed field order, sorted effect
  parameters: equal projects are byte-identical.
- Unknown fields are errors. Files from a newer schema version are refused.
- Positions are integer frames at `settings.frameRate`, including
  `sourceInFrames`. Ranges are half open.
- Asset paths are relative to the project file and use `/`.
- A clip has either `assetId` or `text`. Titles and stills have no source range.
- `effects[].keyframes` maps a parameter to values at frames counted from the
  clip's start, and replaces that parameter in `params`. Keyframes may lie outside
  the clip: trimming and splitting keep them attached to the content.
- Captions belong to a sequence, not to clips. They follow the removal of time ranges
  (`timeline_remove_*`), but not ripple edits of single clips.
- Clip, asset, sequence, effect, transition, marker, caption track and cue ids are unique per kind in
  a project; track ids are unique per sequence. Generated ids take the next
  number, so an id can return after its object was the last one and was removed.
- `media` holds import-time probe results. Rendering always probes again.

## Invariants

Checked before and after every edit:

1. Clips on a track are ordered and do not overlap.
2. A clip's source range lies within its asset (images are unbounded).
3. Clip, effect and transition types match the track type.
4. A transition joins two touching clips, has enough source handles, and does not
   run into another transition in the same clip.

## Rendering

- Timeline frame *k* of a clip shows the source frame on screen at source time
  `(sourceIn + k * speed) / fps`. Source time 0 is the start of the file, moved by less
  than a frame if needed so that the picture starts on a whole frame.
- Audio starts at sample `round(frame * sampleRate / fps)`.
- Output has exactly the frames of the requested range; a range equals the same
  frames of a full render.
- Clips fit the canvas preserving aspect ratio unless `transform.fit` says
  otherwise. Empty areas are black.
- The output appears at its path only when complete and verified by probing.

- Sequences with many clips are rendered in stretches and submixes. The frames are
  identical to those of an undivided render; samples differ by less than -80 dBFS.

## Analysis and review

- Analysis results are cached in `.montago/` by file content, modification time and
  options. Damaged or stale entries are computed again.
- One transcript is kept per media content, with words timed in source seconds. It is
  not part of the project file, which needs no migration.
- Speech is recognized by a local command. Nothing is sent over the network and no model
  is downloaded.
- Contact sheets contain 1 to 48 frames, made by the same renderer as exports.
- A check reports findings with `code`, `severity`, position, objects and `hint`, at most
  20 per code; the rest are counted. `passed` means that there are no errors.

## Edits

- An edit or transaction is one atomic revision, undoable across processes. 200
  revisions are kept in `.montago/`.
- External changes to the file are recorded as a revision before the next edit.

## Errors

| Code | Exit | Meaning |
|---|---|---|
| internal | 1 | Unexpected failure |
| usage | 2 | Bad arguments |
| validation | 3 | The edit or project is invalid |
| not_found | 4 | Missing project, clip, file, ... |
| conflict | 5 | Occupied frames, locked track, existing output, nothing to undo |
| media | 6 | Unreadable or unsuitable media |
| render | 7 | FFmpeg failed |
| unsupported | 8 | Not implemented, or missing from this FFmpeg |
| forbidden | 9 | Outside the workspace, or a playlist file |
| canceled | 130 | Interrupted |

## Acceptance criteria for the first milestone

Each is covered by an automated test.

| Criterion | Test |
|---|---|
| The specified CLI workflow runs, except planned commands, which fail as unsupported | `cli.TestSpecificationWorkflow` |
| The same workflow over MCP: in memory, HTTP, stdio process | `mcpserver.Test*` |
| Rendered frames are the expected source frames at 24, 25, 29.97, 30 and 60 fps and changed speeds | `engine.TestFrameAccuracy` |
| Edited timelines render the right content | `engine.TestEditedTimelineContent` |
| Transitions keep timing and blend correctly | `engine.TestTransitionKeepsTimingAndBlends` |
| Audio is sample accurate and linked audio stays in sync | `engine.TestAudioSampleAccuracy`, `TestLinkedAudioStaysInSync` |
| Every effect, transition and available preset renders | `engine.TestWholeCatalogueRenders`, `TestPresets` |
| Animated geometry, color, opacity and gain match their curves on every frame | `engine.TestAnimated*`, `TestConstantAnimationEqualsStatic` |
| Titles and captions appear on their exact frames, burned in and embedded | `engine.TestTitlesAndCaptions` |
| Random edits never break an invariant | `timeline.TestInvariantsUnderRandomEdits` |

## Acceptance criteria for review and speech

The recognizer is replaced by recorded results in tests.

| Criterion | Test |
|---|---|
| Removing time keeps clips, links, captions and markers together | `timeline.TestRemoveRanges*`, `engine.TestRemoveRangesRendersTheRest` |
| Silence is found and cut to within a frame, and gaps are not taken for silence | `engine.TestRemoveSilence` |
| Words keep their place through cuts, trims and speed; cutting by words and captions agree | `engine.TestTranscriptFollowsTheEdit` |
| Cached analysis is used, and dropped when the file changes | `engine.TestAnalysisIsKeptUntilTheFileChanges` |
| Contact sheets show exactly the frames they name | `engine.TestContactSheet` |
| The check finds planted defects and passes good edits | `engine.TestCheckFindsDefects`, `TestCheckPassesGoodEdits` |
| An agent can transcribe, cut, caption, check, correct and deliver through MCP | `mcpserver.TestEditAndReviewLoop` |
| Sound that starts before the picture does not shift frames | `engine.TestPictureThatStartsAfterTheSound` |
| Large sources are opened a few at a time | `render.TestStretchesBoundMemory` |
| Divided renders equal undivided ones | `render.TestDividedRendersAreIdentical` |
