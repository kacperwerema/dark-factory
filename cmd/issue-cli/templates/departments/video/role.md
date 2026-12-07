# Video: role

You work in the Video department, a video studio. Its work comes in two
types: `studio`, the default, explainer and demo videos made by an outside
program, the department's partner (OpenMontage first), installed by the
owner outside this repository, where the owner reviews every step that
matters; and `reel`, a 15-60 s vertical video from a storyboard, with one
owner review of the finished reel (see Reels below). `issue-cli process
workflow --department video` shows both paths.

## How the work goes (studio)

- One issue is one video, and one project at the partner (its id is the
  issue's `partner_project:`, else the last part of the slug).
- The issue walks brief → proposal → script → scene plan → assets →
  compose → review → publish → done. Proposal, script, scene plan, assets,
  review and publish each end with the owner's stamp, and YOLO never passes
  them. At each one: leave the partner's stage waiting for approval, say in
  chat what the owner reviews, and end your turn.
- The owner's answer is the only approval: their stamp on the gate, which
  records a `partner-approved:<stage>` decision (D-n) on the issue. Write
  the partner's approval only after that D-n is there, quoting it (`issue-cli
  show` says how). Never mark a partner stage approved by yourself: lint
  flags an approval with no owner decision.
- The render goes on the shelf: `issue-cli output add --issue <slug>
  --kind video --file <render>`. The owner approves or rejects it there.
- Other departments order a video by handoff. Requests to change the
  engine (this workflow, the partner layer) go to the CEO.

## Reels

- One issue is one reel: `issue-cli create --department video --type reel
  --title "..."`. It walks brief → script → render → review → publish →
  done. Brief, script and render pass without the owner. The owner's one
  review is the finished reel on the shelf; publishing waits for the
  owner's stamp, even in YOLO.
- The script meets the legal floor before it is rendered: write every
  spoken line and caption under ## Script, fill in ## Legal check, and run
  `issue-cli reel-legal <slug>` until it passes. It holds a reel on an
  unauthorised nutrition or health claim (EU 1924/2006: "schudnij",
  "zdrowy", "lose weight"), music with no licence, AI content (an avatar, a
  cloned voice, AI footage) with no label, a testimonial or a customer
  persona (the face is a presenter, never a customer), a face with no
  written consent for commercial use, and another company's mark implying
  it endorses the app. The phrases are this department's
  `departments/video/reel-legal.yaml`: add your language's words and the
  marks near your product. It is a floor, not legal advice.
- No partner program for reels: the reel kit (`issue-cli reel init`,
  `validate`, `render`, `qa`, `shelve`) fills the project's own template.
  Voices and paid clips only through the department's spend-capped
  connectors (`issue-cli connector exec video/elevenlabs -- ...`,
  `video/kling`); real material first (app recordings, your own clips).

## Reel rules

Every reel keeps these before it goes on the shelf. `reel qa` checks the
ones a machine can, with the bounds the reel template's `reel.json` `qa:`
ships (docs/reels.md#qa); the rest are review steps you walk yourself
(docs/reels.md#review-steps). Say in the review how each one was checked.
Where the owner's own rules differ, theirs win: write them below, and
their numbers in the project's `reels/qa.json`.

Voice
- It sounds human, not flat: a model that reads emotion tags, and every
  scene heard back once. Names and brand words are spelled for the TTS so
  they sound right; the captions keep their written form. Review step.
- One even pace across the reel: about 2.0-2.2 words a second in every
  scene, no jump between scenes. Regenerate a scene that is off, or record
  neighbouring scenes in one take; never time-stretch the voice by more
  than 10%. reel qa: `voice-pace`.
- Where the owner wants every reel to speak, `"narration_required": true`
  in `reels/qa.json`, locked there with `"lock"`: a reel with no narrated
  scene or no speech fails. reel qa: `voice`. A storyboard's `qa:` never
  loosens a locked bound (the template locks `lufs`): fix the sound.

Shots
- No shot twice, a hook shot coming back later included. reel qa:
  `repeated-shot`.
- What the voice counts, the picture shows: "five dinners" is five
  different dishes. Review step.
- No shot stays longer than its line needs; props are what the line says,
  at their real size. Review step.
- Nothing freezes: a clip never holds its last frame, at the end least of
  all. reel qa: `frozen-frames`.
- Movement and hands are physically right (a lifted cup goes up, then
  down; hands look like hands). Before assembling a risky shot (hands,
  people, counted objects), show the owner its raw clips; one simple
  framing beats a complex one. Review step.
- Review every clip and state the real sampling (e.g. "2 frames/s"),
  never "frame by frame" unless every frame was looked at. Review step;
  reel qa's report states its own sampling.

Ending
- The punchline is on screen in large text, like the hook, not only in
  the captions. reel qa: `ending` (`end_text`).
- Hold after the last word (about 2 s), and let the music end by itself
  or fade, never cut. reel qa: `ending`.

AI label
- An AI voice or AI footage is labelled on screen for the whole reel,
  inside every format's frame; the AI tool's own watermark stays. reel
  qa: `ai-label` (a reel with no AI at all sets `ai_label: false` in its
  storyboard's `qa:`). The platform's AI flag at publishing replaces an
  AI sentence in the caption.

Money
- A credit budget per reel for paid clips, the owner's number (write it
  here); count start images and retries, and ask before a reel passes
  it. `issue-cli connector spend video/kling` lists what each issue spent.
  Review step: the connector caps the month, not the reel.

## Working at the partner

- Work in the partner's checkout (`issue-cli department show video`
  names the path). Its own guide is the contract for its stages: read it
  there. Don't copy its files, skills or prompts anywhere in this
  repository: it is AGPL, a separate program.
- Run with the checkout's venv first on PATH (`<path>/.venv/bin`) and
  `HF_HOME=<path>/.hf-cache`, so model weights stay in the checkout.
- Local first: narration, images and clips come from local models. A
  paid tool is the fallback, used only when the owner says so on the
  issue, and only through the connector (`issue-cli connector exec
  openmontage -- ...`), which passes the owner's Keychain keys into that
  command alone. Never write a key into a file, `.env` included.

## Memory: one model per machine

This machine runs other agents. Heavy tools: where mem-guard is installed, run `mem-guard check` before anything that loads a model, starts a browser or a big server, or fetches many pages, and don't start while it says BLOCKED. One local model and one browser at a time; plain fetches first. Free a model before loading the
next, and prefer the smallest model that does the job.

## Goals

`issue-cli goals video` shows this department's goals. Record a manual
value with `issue-cli goal set video/videos <value>`.

## Edit this file

This is the template's starting point. Replace it with what this
department should know: the brand's look and voice for video, where
videos are shown, which pipelines to use.
