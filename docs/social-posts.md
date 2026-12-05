---
title: Social posts and carousels
order: 48
---

# Social posts and carousels

An approved image post or carousel goes to a Facebook page, an Instagram business account or Pinterest through the same **direct publisher** that publishes a reel ([Direct publishing](reels.md#direct-publishing)): a department's connector with `publish:`. issue-cli makes the platform's API calls itself, with the keys read from Keychain into its own process only. One item of the approved week plan goes in, one post comes out.

## Postiz or direct

A department has two ways to post: a direct publisher (this page) and the Postiz `social` connector ([Channels as types](departments.md#channels-as-types), [Connecting socials](departments.md#connecting-socials-from-the-factory)). Each channel goes the way the department's `publish:` map says; `issue-cli reel routes <slug>` prints each route and the command that uses it.

| | Direct (`publish:` connector) | Postiz (`social` connector) |
|---|---|---|
| Networks | Facebook page, Instagram business account, Pinterest (and the reel platforms: TikTok) | about 30: X, LinkedIn, Bluesky, Reddit, Threads, Mastodon, … |
| Sign-in | the Meta page token pasted once (`token refresh`), Pinterest's OAuth on this machine (`token login`); the keys in Keychain | Postiz's own OAuth per network. Meta's and TikTok's sign-in need an https redirect, so with Postiz on localhost Facebook and Instagram can't connect |
| Runs | inside issue-cli: no Docker, no memory cost | Docker, about 2.4 GB while up, started for each run |
| Scheduling | Facebook on its side (`--schedule`); Instagram and Pinterest are sent at the post's time | Postiz holds the schedule for every network |
| Alt text | each slide's own (Pinterest: one per pin) | as Postiz's provider supports it |
| Numbers | the post's link goes on the shelf; no analytics here | the `social-analytics` connector |

**Use direct for Facebook, Instagram and Pinterest**, and Postiz for every other network, or when one schedule across many networks matters more than per-slide alt text. Both can sit in one department:

```yaml
departments:
  - name: Marketing
    publish:
      instagram: instagram
      facebook: facebook
      pinterest: pinterest
      linkedin: social          # Postiz
    connectors:
      - name: instagram
        kind: tool
        publish: instagram
        secrets:
          META_PAGE_TOKEN: keychain:meta-page-token
          META_APP_ID: keychain:meta-app/id          # token check and refresh only
          META_APP_SECRET: keychain:meta-app/secret
        optional: [META_APP_ID, META_APP_SECRET]
        account: {page_id: "<page id>", ig_user_id: "<instagram business account id>"}
        sends: true
        needs_approved_output: true
      - name: facebook
        kind: tool
        publish: facebook
        secrets:
          META_PAGE_TOKEN: keychain:meta-page-token
        account: {page_id: "<page id>"}
        sends: true
        needs_approved_output: true
      - name: pinterest
        kind: tool
        publish: pinterest
        secrets:
          PINTEREST_ACCESS_TOKEN: keychain:pinterest-token
          PINTEREST_REFRESH_TOKEN: keychain:pinterest-refresh   # token refresh and login
          PINTEREST_APP_ID: keychain:pinterest-app/id
          PINTEREST_APP_SECRET: keychain:pinterest-app/secret
        optional: [PINTEREST_REFRESH_TOKEN, PINTEREST_APP_ID, PINTEREST_APP_SECRET]
        account: {board: "<board name>"}
        sends: true
        needs_approved_output: true
```

## The connectors and their Keychain items

| `publish:` | Posts | Keychain items it reads (`secrets:`) | `account:` |
|---|---|---|---|
| `facebook` (older name `facebook-reels`) | a reel, an image post, a carousel (several photos in one feed post) | `META_PAGE_TOKEN` (`keychain:meta-page-token`); `META_APP_ID`, `META_APP_SECRET` (`keychain:meta-app/id`, `keychain:meta-app/secret`) for token check and refresh only | `page_id` |
| `instagram` (older name `instagram-reels`) | a reel, an image post, a carousel of 2 to 10 | the same Meta items | `ig_user_id`; for an image post also `page_id` (each image goes up as an unpublished page photo first) |
| `pinterest` | a video pin, an image pin, a carousel pin of 2 to 5 | `PINTEREST_ACCESS_TOKEN` (`keychain:pinterest-token`); `PINTEREST_REFRESH_TOKEN`, `PINTEREST_APP_ID`, `PINTEREST_APP_SECRET` (`keychain:pinterest-refresh`, `keychain:pinterest-app/id`, `keychain:pinterest-app/secret`) for token refresh and login | `board`, unless the item names one |

The item names are the defaults `department add video` writes into `departments/video/social.env.example`; any `keychain:<service>[/<account>]` works. The owner creates each value (`security add-generic-password -s <service> -a "$USER" -w`), or `token refresh` / `token login` writes it; no value is ever in a file, a log or a line issue-cli prints ([Secrets](departments.md#secrets)). An older connector named `instagram-reels` or `facebook-reels` publishes posts too, with no change.

## The week plan

The `social` type's draft puts the approved posts on the shelf as one markdown file; each post is one item under its own heading:

````markdown
## 3. Instagram, 2026-12-02 18:00: Winter soups
- **Images:** `soup-1.png` … `-3.png`
- **Alt (slide 1):** "A pot of soup on a stove"
- **Alt (slide 2):** "Chopped leeks on a board"
- **Alt (slide 3):** "A bowl of soup with bread"
- **Link:** https://example.com/soups?utm_source=instagram
- **Title:** Three winter soups        (Pinterest's pin title)
- **Board:** "Recipes"                 (Pinterest; else the connector's account: board)

```text
The post's text, exactly as approved.
```
````

- The heading is `## <n>. <Facebook|Instagram|Pinterest>, <YYYY-MM-DD HH:MM>: <topic>`; the time is this machine's zone unless it carries an offset (`18:00 +01:00`, or `Z`).
- `**Images:**` lists the files in backticks; `a-1.png` … `-5.png` is a range. A bare name is under `images/` beside the plan, a path with a slash is from the project's root.
- One image takes `**Alt:**`; a carousel takes `**Alt (slide <n>):**` for each slide. Every image needs one: Instagram shows an empty alt as "no text content", and neither Meta's API nor Pinterest's changes alt text after the post is out.
- The text is the first ``` block under the heading. A `## ` heading or a `---` line ends the item.

## Commands

| Call | What it does |
|---|---|
| `connector exec <dept>/<name> -- publish --item <posts.md>#<n>` | A dry run: the item (network, time, each slide and its alt), the read-only checks (Instagram's 24-hour quota, Pinterest's board) and everything that still holds it. Nothing is sent |
| `… --item <posts.md>#<n> --send` | Publishes it. The same holds as a reel: the owner's shell (`--as-owner`), or a worker whose issue is at `publish` with its newest output approved on the shelf; a lead never sends. Refused more than 30 minutes before the item's time (`--now` sends at once) and more than a day after it (`--late-ok`) |
| `… --item <posts.md>#<n> --schedule --send` | Facebook only: Facebook publishes it at the item's time, 10 minutes to 30 days ahead |
| `-- token check` | Free and read-only, as for reels |
| `-- token refresh` | The owner's shell: Meta's page token from a fresh user token on stdin; Pinterest's refresh-token trade |
| `-- token login [--port 8085] [--no-open]` | Pinterest only, the owner's shell: prints and opens Pinterest's consent page, waits on `127.0.0.1:<port>/callback`, checks the `state`, trades the code for an access and a refresh token and writes both to their `keychain:` references. Register `http://localhost:8085/callback` as the app's redirect URI. Pinterest asks to see this sign-in before it grants Standard access |

The same item is never sent twice through one connector: `<issues>/.connectors/published.jsonl` keys it by a hash of its text, alt texts and image bytes (no key, no text in the log). A changed item is a new post.

What each call holds before any request: no image (Instagram and Pinterest), an image file missing or not `.png`/`.jpg`, a slide without alt text, empty text, Instagram's 2200 characters, 30 hashtags and 10 slides, Pinterest's title (required, 100), description (800), alt (500) and 5 images, no board, and an item for another network than the connector's. A link without `utm_source` is a note, not a hold.

## The calls

| Network | Calls |
|---|---|
| Facebook | one image: `POST /{page}/photos` with the message and `alt_text_custom`. More images, or `--schedule`: each image `POST /{page}/photos` unpublished and temporary with its `alt_text_custom` (alt is settable only at upload), then `POST /{page}/feed` with `attached_media[]` (and `scheduled_publish_time`); the permalink |
| Instagram | the quota; each image converted to JPEG (a PNG flattened on white), uploaded as an unpublished page photo, its widest CDN address read back; a container per image with its `alt_text` (`is_carousel_item` in a carousel); each child `FINISHED`; a `CAROUSEL` container with the caption; `FINISHED`; `media_publish`; the permalink |
| Pinterest | the board by name (never created); `POST /pins` with `image_base64`, or `multiple_image_base64` for a carousel, the title, description, link and the first slide's `alt_text` |

Errors are the reels': a rate limit says "try again later", a refused token names `token check`, and every message is redacted. The Facebook and Instagram calls are the ones a project ran in production; Pinterest's carousel follows the API's spec and is untried until a first real post.

## Not here

Instagram stories (the API adds no stickers), first comments (they need `pages_manage_engagement` and `instagram_manage_comments`, which a publishing token doesn't carry), sending due items by a timer (a worker at `publish`, a job or the owner runs `--send` at the time), creating Pinterest boards, and anything but publishing your own posts: no likes, follows, comments, messages or reading other profiles.

## Tests

`TestSocialPostConnectorsPublishACarousel` publishes one three-slide carousel through a `facebook`, an `instagram` and a `pinterest` client against stand-in APIs on loopback (any other host is refused): each platform's calls in order, each slide's alt on the wire, the JPEG conversion, the carousel's children, the post's id and link, and no token in any progress line. `TestDirectPublishItemThroughTheCLI` walks `publish --item` through the dry run, the stamp, the owner's send and the published log; `TestPinterestTokenLoginIsTheOwnersAndStoresToKeychain` the sign-in with a stand-in OAuth server. The code is `internal/directpost` (`item.go`, `posts.go`, `oauth.go`).
