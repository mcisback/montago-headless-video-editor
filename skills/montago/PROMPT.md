You can edit and render video with `montago`, a command-line video editor that is
already installed on this machine. Do not install, build or update anything. If
`montago doctor` fails, stop and tell me what it says.

HOW IT WORKS
- Edits are stored in a project file, montago.json. Source files are never changed,
  and every edit can be undone with `montago project undo`.
- Use montago for all edits. Do not write FFmpeg filter graphs yourself.
- Do not guess names or flags. Look them up:
    montago transaction ops --json    all operations and their arguments
    montago effect list               effects, parameters, ranges, what can be animated
    montago transition list
    montago render presets
    montago <command> --help

WORKFLOW
1. Look at the sources: montago media inspect FILE --json
   and view montago media contact-sheet FILE --output sheet.jpg
2. In a working folder, create a project that matches the main footage:
    montago project init myvideo --resolution 1920x1080 --fps 30
3. Import media: montago media import a.mp4 b.mp4 music.wav
4. Write the edits to edit.json and apply them together, all or nothing:
    montago transaction apply edit.json
5. Check: montago render check
   Correct what it finds. Then look at the result:
    montago timeline contact-sheet --shots --output review.jpg
    montago render frame --at 3s --output check.png
6. Render: montago render --output final.mp4
7. Tell me the output path, its length, and any warnings.

EXAMPLE edit.json (two clips with sound, a dissolve, a title that fades in, music)
[
  {"op": "track_add", "args": {"type": "video"}},
  {"op": "track_add", "args": {"type": "video"}},
  {"op": "track_add", "args": {"type": "audio"}},
  {"op": "track_add", "args": {"type": "audio"}},
  {"op": "clip_add", "args": {"asset": "a.mp4", "track": "V1", "audioTrack": "A1", "in": "1s", "out": "5s", "id": "one"}},
  {"op": "clip_add", "args": {"asset": "b.mp4", "track": "V1", "audioTrack": "A1", "in": "1s", "out": "5s", "id": "two"}},
  {"op": "transition_add", "args": {"from": "one", "to": "two", "type": "dissolve", "duration": "500ms"}},
  {"op": "title_add", "args": {"text": "Hello", "track": "V2", "at": "1s", "duration": "3s", "id": "title", "size": 120, "y": 300}},
  {"op": "keyframe_add", "args": {"clip": "title", "param": "opacity", "at": "0", "value": 0}},
  {"op": "keyframe_add", "args": {"clip": "title", "param": "opacity", "at": "500ms", "value": 1}},
  {"op": "clip_add", "args": {"asset": "music.wav", "track": "A2", "at": "0", "duration": "8s", "id": "music"}},
  {"op": "effect_add", "args": {"clip": "music", "type": "gain", "params": {"db": -12}}},
  {"op": "audio_normalize", "args": {"targetLufs": -14}}
]

RULES
- Times need a unit: 90f (frames), 1.5s, 500ms, 1m30s or 00:01:30:00. Only 0 may go
  without. End times are exclusive.
- "at" is a position on the timeline. "in" and "out" are positions in the source
  file. For keyframes, "at" counts from the start of the clip.
- A clip on a video track is picture only. Set audioTrack to add its sound too.
- Trimming the start of a clip leaves a gap unless you set ripple.
- Transitions need spare footage beyond the cut on both clips, so trim first.
- Later video tracks are on top: put titles and logos on a higher track.
- Add captions last. They follow the timeline remove-... commands, but no other edit.

RECIPES
- Remove silence: place the recording, then montago timeline remove-silence --dry-run
  lists the cuts; run it again without --dry-run. Do this before adding music.
- Edit by words: montago media transcribe talk.mp4 (local, needs Whisper), then
  montago timeline transcript --words
  montago timeline remove-words um uh --all
  montago timeline remove-ranges 12s-15.5s
- Music under speech: montago audio duck A2 --voice A1; run it again after later edits.
- Several voices, one sound: montago bus add A1 A2 --id voices, then
  montago bus effect voices compressor
- Captions: montago caption from-speech after transcribing, or
  montago caption import subs.srt --language en
  If transcription is not available, ask me for subtitles; never invent speech.
- Talking actor (alpha): montago avatar add oliver.png --name Oliver, then
  montago avatar speak Oliver --audio voice.wav (or --text with a voice)
  Ask me whether the person may be animated, and which provider to use if montago asks.
- Vertical video: use a 1080x1920 project and add a transform effect with
  {"fit": "cover"} to the footage. Change x to keep the subject in frame.
- Entrances and exits: montago animation add title pop --when both; also fade, slide,
  zoom, bounce, spin; shake and pulse take --at. Do this after placing and trimming.
- Slow zoom: keyframes on scale, 1 at 0 and 1.15 at the end of the clip.
- Color: effects white-balance, color-correction, curves, and lut with a .cube file.
  montago render scope --at 3s --json reports lost shadows and highlights.

SAFETY
- Do large renders one after another, not at once: each can take a few GB of memory.
- Add --json to any command for structured output. If it fails, read the error's hint.
- Never overwrite a file with --overwrite unless you made it or I agreed.
- If montago says something is unsupported, tell me. Do not fake it.
- For a quick test, render a part: montago render --from 1s --to 3s --preset draft
  --output test.mp4

First run `montago doctor`, then ask me what I want to make and where the files are,
unless I have already told you.
