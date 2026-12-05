# Example reel: a worked storyboard set

One whole reel, made the way a project's Video department makes one, for a made-up product (a houseplant-care app, brand "Brand"). Copy it for a first reel and replace the copy, the brand and the media; it is never a project's own brand (that is the project's brand profile).

| File | What it shows |
|---|---|
| `storyboard.json` | the reel in 9:16: a hook of three cuts with a stamp on each (`stamp`), a phone scene from an app recording, a scene of the owner's own footage, a closing card; the AI label (`label`), licensed music ducked under the voice |
| `storyboard-4x5.json` | the same reel for a 4:5 feed (`format: "4:5"`): only `format` changes, the template places everything in the 1080x1350 frame |
| `storyboard-captions-en.json` | the same reel with a Spanish voice and English captions: `language` is the voice's, `captions.language` the captions', and each scene's `captions` lines are timed on the voice's words (docs/reels.md, Captions in another language) |
| `clip-prompts.json` | the prompt for each AI clip, the same text as the storyboards' `prompt`: one clip per shot, each a different shot (reel qa's `repeated-shot`) |
| `costs.md` | the cost sheet to keep beside a reel: each paid tool's units, its share of the plan, the month's cap left |

The prompts carry what earlier reels learned: say what must not be in the frame (faces, text, logos, a phone's screen or a camera app), and that every object rests on a surface.

## Render it

The storyboards name files the department's connectors make; none ships here.

1. Media: the app recording (`media/app-snap.mp4`) and the owner's clip (`media/watering.mp4`) are the project's own; the AI clips come from `issue-cli connector exec <dept>/kling -- ...` with the prompts in `clip-prompts.json`; the music is a track the project has a licence for (`music.licence.ref`).
2. Voice: `issue-cli connector exec <dept>/elevenlabs -- tts --placement narrator --text-file <scene>.txt --out audio/<scene>.mp3 --alignment audio/<scene>.words.json`, one take per scene (`narrator-es` for the Spanish one).
3. `issue-cli reel validate examples/story/storyboard.json`, then `issue-cli reel render examples/story/storyboard.json --template .` and `issue-cli reel qa <mp4> --storyboard examples/story/storyboard.json --template .` until it is green.
