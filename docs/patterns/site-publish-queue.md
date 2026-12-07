---
title: A site that publishes on a date
---

# A site that publishes on a date

The site side of the [publishing queue](../departments.md#publishing-queue), for a site built from git (Astro here; any static site generator works the same way). The department queues an approved post (`issue-cli output queue <id>`), which prints its planned time; the worker puts that time in the post and merges it. The site must then:

1. **hide** a post whose time hasn't come, everywhere: its own page, the blog list and tag pages, the sitemap, RSS, `llms.txt` and the lastmod data;
2. **build every day** at the release time, not only on a push, so the post appears on its day without anyone merging anything;
3. **tell search engines only about the new URLs** (IndexNow), not the whole site each day.

Then `issue-cli output release` (the lead's check-in) finds the URL answering 200 and marks the output published. A post the site still hides answers 404, and the release holds it and says so.

A Ghost site needs none of this: the publish step passes the planned time as `cms-ghost.sh publish --at <time>` and Ghost schedules it.

The names below (`orchard.example`, `src/lib/blog.ts`) are placeholders: put the filter where the site already filters drafts.

## 1. A date in the post, one filter for everything

Add `publishAt` to the content collection's schema, beside the `draft` flag the site may already have:

```ts
// src/content.config.ts
import { defineCollection, z } from "astro:content";

const blog = defineCollection({
  schema: z.object({
    title: z.string(),
    pubDate: z.coerce.date(),
    draft: z.boolean().default(false),
    // The queue's planned release (issue-cli output queue prints it).
    // Unset: live as soon as it is merged.
    publishAt: z.coerce.date().optional(),
  }),
});

export const collections = { blog };
```

The worker writes the time `output queue` printed, with its zone:

```markdown
---
title: "When to prune an apple tree"
pubDate: 2026-12-08
publishAt: 2026-12-08T09:00:00+01:00
---
```

One function decides what is live, and every place that lists posts uses it, so none of them can leak a post early:

```ts
// src/lib/blog.ts
import { getCollection, type CollectionEntry } from "astro:content";

// BUILD_TIME is when this build runs: a post goes live with the first
// build at or after its publishAt.
const BUILD_TIME = new Date();

export function isLive(post: CollectionEntry<"blog">, now = BUILD_TIME): boolean {
  if (post.data.draft) return false;
  const at = post.data.publishAt;
  return !at || at.getTime() <= now.getTime();
}

export async function livePosts() {
  return (await getCollection("blog", (p) => isLive(p))).sort(
    (a, b) => b.data.pubDate.getTime() - a.data.pubDate.getTime(),
  );
}
```

Use `livePosts()` (or `isLive`) in:

- **the post pages**: `getStaticPaths()` returns only live posts, so a queued post has no page at all and its URL answers 404 until its day (a hidden link is not enough: a crawler that guesses it, or an old sitemap, would find it);
- **the blog list, tag and category pages**, and any "latest posts" block;
- **the sitemap**: with `@astrojs/sitemap`, a `filter` that drops the URLs of posts not live (or build the sitemap from `livePosts()`);
- **RSS** (`src/pages/rss.xml.ts`): items from `livePosts()`;
- **`llms.txt`** and any other machine-readable index: from `livePosts()`;
- **lastmod** (a helper such as `src/lib/lastmod.mjs` that dates pages for the sitemap): skip posts not live, so a queued post doesn't move a list page's date.

## 2. A daily build

Build on every push as before, and once a day at the release time, so the day's posts appear without a merge. In GitHub Actions:

```yaml
# .github/workflows/deploy.yml
on:
  push:
    branches: [main]
  schedule:
    # 08:05 UTC = 09:05 in Central Europe in winter: a few minutes after the
    # department's release time (at: "09:00"), in UTC. Cron has no time zone:
    # check it again when the clocks change.
    - cron: "5 8 * * *"
  workflow_dispatch: {}
```

The rest of the job stays as it is. A scheduled run builds from the default branch, so a queued post must be merged there.

## 3. IndexNow for the new URLs only

After the deploy, send IndexNow the URLs that are new or changed in this build, not the whole sitemap: on a daily build that is the day's one or two posts (and the list pages that now show them). Keep the last deployed sitemap and diff:

```bash
# after the deploy step; KEY is the IndexNow key the site serves at /<KEY>.txt
curl -fsS https://orchard.example/sitemap-0.xml -o new.xml
# old.xml: the sitemap the last deploy published (an artifact or a cache)
comm -13 <(grep -o '<loc>[^<]*' old.xml | sort) <(grep -o '<loc>[^<]*' new.xml | sort) \
  | sed 's/<loc>//' > urls.txt
if [ -s urls.txt ]; then
  jq -Rn --arg key "$KEY" '{host: "orchard.example", key: $key, urlList: [inputs]}' < urls.txt \
    | curl -fsS -H 'Content-Type: application/json' -d @- https://api.indexnow.org/indexnow
fi
```

The key is a secret of the repo's Actions, never in the file.

## Check it before the first queued post

- Merge a post with `publishAt` tomorrow: the build has no page for it (its URL is 404), and the list, sitemap, RSS and `llms.txt` don't name it.
- Run the workflow by hand after that time (`workflow_dispatch`): the page is there, and the list, sitemap, RSS and `llms.txt` name it.
- `issue-cli output release --dry-run` then lists it as one to release.
