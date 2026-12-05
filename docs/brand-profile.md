---
title: Brand profile
---
# Brand profile

A project's brand profile is one checked file, `departments/brand.yaml` under the project root. It holds what every department's work needs to know about the brand: its name and look, how it speaks, what sets it apart, who it is for, and the legal lines a piece has to carry. Every department issue's briefing includes it, in a `### Brand profile` block under `## Your department`, so a Video worker writing a reel script and a Marketing worker writing a page start from the same facts. Each project has its own values. Dark Factory ships the schema (`internal/brandprofile`), this page and an empty example (`issue-cli brand init`).

## Commands

| Command | What it does |
|---|---|
| `issue-cli brand init` | Writes the empty profile to `departments/brand.yaml`: every field, with a comment on each. It never writes over an existing file. |
| `issue-cli brand check` | Checks the profile against the schema. Prints `brand: ok`, or one line per problem with the field named by its path (`departments/brand.yaml: icp[0].who: missing: who the segment is`), and exits 1. |
| `issue-cli brand show [--department <key>]` | Prints what a briefing carries: every field that is set, and the legal lines for `<key>` (with no `--department`, every department's). |

The empty example fails `check` until its required fields are filled, which is intended: the failures list what to write. `issue-cli health lint` (the `departments` check) also flags a profile that breaks the schema, one finding per field. A project without a profile gets no lint finding, because the profile is optional.

## What the briefing carries

- **No profile:** one line, `No brand profile yet (departments/brand.yaml): issue-cli brand init writes the empty example; fill it in with the owner`. Nothing is refused, so the work goes on as before.
- **A broken profile:** one line naming each broken field and `issue-cli brand check`. None of the values are carried, so no worker uses half-read facts.
- **A valid profile:** the block. Brand, tagline, colours, fonts and logo come one per line. Then the voice (tone, style, do, don't), each pronunciation, the USP, each ICP segment, the legal lines for this department, and the longer docs. The block is capped at 4 KB; past that, it points to `issue-cli brand show`.

## Fields

Everything that isn't required can be filled in over time. A key the schema doesn't name is refused with its line number and the keys its section takes, so a typo never drops a value without anyone noticing. The schema has no place for a key, token or account id, and none belongs in the file. Secrets stay in the Keychain ([Connectors](departments.md#connectors)).

| Field | Type | Required | What it holds |
|---|---|---|---|
| `version` | number | yes | The schema version, `1`. |
| `name` | text | yes | The brand as written in captions, copy and the end card. |
| `tagline` | text | no | One line under the name. |
| `branding` | section | no | How the brand looks. |
| `branding.colors` | section | no | Hex colours: `#rgb`, `#rrggbb` or `#rrggbbaa`. |
| `branding.colors.primary` | colour | no | The main brand colour. |
| `branding.colors.accent` | colour | no | The second colour, for highlights. |
| `branding.colors.text` | colour | no | Text on the background. |
| `branding.colors.background` | colour | no | The background. |
| `branding.fonts` | section | no | Font family names. |
| `branding.fonts.heading` | text | no | Headings, stamps, the end card. |
| `branding.fonts.body` | text | no | Body text and captions. |
| `branding.logo` | path | no | Relative to the project root; it must exist. |
| `voice` | section | yes | How the brand speaks. |
| `voice.tone` | text | yes | One line on the brand's tone. |
| `voice.style` | text | no | Sentence length, person, formality. |
| `voice.do` | list of lines | no | What the copy and the script always do. |
| `voice.dont` | list of lines | no | What they never do. |
| `voice.pronunciation` | list | no | How a TTS voice must be given a word it misreads, one entry per word and voice. |
| `voice.pronunciation[].word` | text | yes, per entry | The word as written. |
| `voice.pronunciation[].say` | text | yes, per entry | The spelling the voice says correctly. It goes only into the TTS text; captions, copy and the legal check keep `word`. |
| `voice.pronunciation[].voice` | text | no | The voice it was checked with (a placement such as `narrator`, or a voice id). Empty means every voice. |
| `voice.pronunciation[].checked` | text | no | The take or the date it was heard right. A new voice or model is checked again. |
| `usp` | list of lines | yes, at least one | What sets the brand apart. |
| `icp` | list | yes, at least one | Who the brand is for, one entry per segment. |
| `icp[].who` | text | yes, per entry | The segment. |
| `icp[].problem` | text | no | Their problem, in their words. |
| `icp[].where` | text | no | Where they are and how to reach them. |
| `legal` | section | no | Lines a piece must carry. |
| `legal.disclaimers` | list | no | One entry per line. |
| `legal.disclaimers[].text` | text | yes, per entry | The line exactly as it must appear. |
| `legal.disclaimers[].for` | list of department keys | no | Which departments carry it (`video`, `marketing`). Leave it empty, or write `all`, for every department. |
| `sources` | list of paths | no | The longer docs the profile rests on, relative to the project root, for example `departments/marketing/brand.md` and `departments/marketing/icp.md`. Each must exist. |

```yaml
version: 1
name: Orchard
voice:
  tone: Warm and plain, like a neighbour
  pronunciation:
    - {word: Orchard, say: Or-churd, voice: narrator, checked: reels/spring/s1.mp3}
usp: [Plans the week in two minutes]
icp:
  - {who: Busy parents, problem: No time to plan the week, where: Parenting groups}
legal:
  disclaimers:
    - {text: Not medical advice., for: [video]}
sources: [departments/marketing/brand.md, departments/marketing/icp.md]
```

## How it fits with what is already there

- **Marketing's brand foundation** ([Brand foundation and research mode](departments.md#brand-foundation-and-research-mode)) writes the researched long form, `departments/<key>/brand.md` and `icp.md`, after the owner approves it. Channel briefs are gated on those files. The profile doesn't replace them. It holds the short, settled lines every department reads: `voice`, `usp` and `icp` come from those docs, and `sources:` names them. After a foundation publishes, copy its settled one-liners into the profile and run `brand check`.
- **A reel's storyboard** ([Reel kit](reels.md)) keeps its own `brand` block (name, colours, font, logo), which is a render input. Take its values from the profile's `name` and `branding`.
- **Brand pronunciation for TTS** goes in `voice.pronunciation`, which every Video briefing carries. `reels/pronunciation.md` was the earlier place for it and nothing checks it. A project that still has one moves its lines into the profile.
- **`reel-legal.yaml`** holds the phrases the reel legal check stops a script on (claims, trademarks). `legal.disclaimers` holds the lines a piece must include. The first is a floor the gate checks; the second is text the worker carries over word for word.
- **`role.md`** stays each department's own free-text context. The profile is shared by all departments and checked.

The profile is generic: no department or project is named in the engine, and every department gets it (factory/factory-departments-floor-map-and-capabilities#D-9). The first real values file belongs to the first project that writes one, in that project's own repository.
