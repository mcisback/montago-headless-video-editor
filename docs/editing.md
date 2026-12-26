# Editing model

**Time.** The timeline is counted in frames at the project frame rate. Inputs
need a unit: `90f`, `1.5s`, `500ms`, `1m30s`, `HH:MM:SS:FF` (non-drop). They are
rounded to the nearest frame. All ranges exclude their end.

**Source time.** In and out points are also given at the project frame rate, so
`2s` means two seconds into the file whatever its own rate is.

**Tracks.** Later video tracks are drawn on top. Clips on a track never overlap.
Audio tracks are summed; there is no automatic gain, so loud mixes can clip
unless you lower gains or normalize.

**Adding clips.** `mode` decides what happens on occupied frames: `strict` fails,
`overwrite` replaces, `insert` splits and pushes later clips right. Without `at`,
the clip goes to the end of the track. A clip on a video track is picture only;
`audioTrack` adds the sound as a linked clip.

**Linked clips** are trimmed, moved, split, slipped, rolled and removed together,
unless `unlinked` is set. Effects are per clip.

**Trim.** Without `ripple`, the remaining content keeps its timeline position, so
trimming the head leaves a gap. With `ripple`, the clip keeps its start and later
clips close up. Ripple affects only the tracks of the clip and its linked clips.

**Transitions** need the clips to touch, and need unused source media beyond the
trimmed ends ("handles"): a centred 1 s transition uses 0.5 s after the first
clip's out point and 0.5 s before the second clip's in point. Clip positions and
the sequence length do not change. `alignment` `start` needs a handle only on the
outgoing clip, `end` only on the incoming one. An edit that makes a transition
impossible removes it with a warning.

**Effects** apply in stack order to the source picture. `transform` and `fade`
always come last. `x` and `y` move the picture's centre in project pixels.

**Grading** effects work on display-encoded Rec. 709 values in 16 bits, in stack
order. Curves are points such as `"0,0 0.25,0.2 1,1"`; `master` applies before the
channels. A `lut` file is referenced like media, relative to the project.

**Keyframes** set a parameter at a time counted from the clip's start. The value
holds before the first and after the last keyframe; `easing` shapes the way to the
next one. `keyframe_add` with `opacity`, `x`, `y`, `scale` or `rotation` adds the
transform effect if it is missing. Trimming keeps animation on the same content,
and changing speed stretches it.

**Titles** are clips with text instead of an asset, drawn at their own size;
`x` and `y` offset the text's centre from the picture's centre.

**Captions** sit above all tracks at sequence times and do not move with clips, so
add them after the cut is final. A track is burned in, embedded or off.

**Loudness.** `audio_normalize` measures the whole mix at render time, applies
one constant gain and limits sample peaks.

**Transactions** apply all operations or none, as a single undo step. Give clips
your own `id` to refer to them later in the same transaction.
