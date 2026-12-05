# @ctxt/astro

Astro content loader for [ctxt](https://context.help) (context.help). It
connects to a ctxt instance, the dpkms server, and loads the objects a
viewer key can see into an Astro content collection at build time. Typical
use: a site that renders the topics a reader is subscribed to (see
[Subscribing to a topic](../../docs/manual/workflows/subscribing-to-a-topic.md)).

The package is not published to npm yet (`"private": true`; the publish name
is the owner's call). Install it from this repository.

## Install

pnpm installs a package from a subdirectory of a git repository:

    pnpm add "github:ContextHelp/ContextHelp#<commit-or-ref>&path:/sdk/astro"

Pin a commit SHA; pnpm records it in the lockfile. npm and bun cannot install
from a subdirectory. The package ships TypeScript source (no build step);
Astro's Vite pipeline compiles it. Requires `astro` `^5.17.0` (a peer
dependency) and Node 22 or newer. pnpm downloads the whole repository
archive, then keeps the subdirectory.

## Use

```ts
// src/content.config.ts
import { defineCollection } from "astro:content";
import { ctxtLoader } from "@ctxt/astro";

export const collections = {
  knowledge: defineCollection({
    loader: ctxtLoader({
      url: "https://publisher.example.net",
      topics: ["agents", "retrieval"], // optional: keep objects with one of these tags
    }),
  }),
};
```

```astro
---
import { getCollection } from "astro:content";
const items = await getCollection("knowledge");
---
{items.map((e) => <h2>{e.data.title}</h2>)}
```

The collection schema is built in (`ctxtObjectSchema`): `id`, `type`,
`subtype` (brief, link, note...), `title`, `content` (raw), `textContent`,
`contentTruncated`, `tags`, `summaries`, `metadata`, `status`, `createdAt`,
`updatedAt`, `source`, `provenance` (`sourceKey`, `pipeline`, `contentHash`,
`registryInfluences`). `entry.body` is the content. Titles come from
`metadata.title`, else the first content line, else the id. Entities are not
loaded in this version.

## Key

Put the viewer key in the environment, by default `CTXT_VIEWER_KEY`
(`keyEnv` names another variable). Mint it with `POST /api/v1/self/keys` or
the reader page. The key is sent as `Authorization: Bearer <key>` and is
never logged. `key: "..."` also works but puts the secret in your config.
Astro does not load `.env` files into `process.env` for the content config:
export the variable, or start the build with `node --env-file=.env`.

## Options

| Option | Default | |
|---|---|---|
| `url` | required | Base URL of the instance |
| `key`, `keyEnv` | `$CTXT_VIEWER_KEY` | Where the key comes from |
| `topics` | all visible | Keep objects carrying one of these tags |
| `statuses` | `["active"]` | Object statuses to keep |
| `pageSize` | 100 | Objects per list request |
| `fullResyncEvery` | `{ builds: 10, hours: 24 }` | See below |
| `strict` | false | Fail the build when the instance is unreachable |
| `concurrency` | 4 | Parallel full-body fetches |
| `maxRetryAfterSeconds`, `maxRetries` | 30, 3 | 429 handling |
| `timeoutMs` | 30000 | Per request |

## What a reader sees

Exactly what the key's viewer sees on the instance: objects tagged with the
topics the reader holds and shared by the topic's policy (the publisher's
`shareable` marker, exclusions and field projection). The loader adds nothing
on top. A projection that omits `content` yields empty content.

## Incremental builds and deletions

Astro persists the collection between builds (`node_modules/.astro/data-store.json`). The loader keeps a
cursor in the collection's meta store and reads
`GET /api/v1/objects?changed_after=<cursor>&status=all&limit=<pageSize>`,
upserting entries with a content digest. Objects too large for a list response
arrive as a preview flagged `content_truncated`; the loader then fetches
`GET /api/v1/objects/{id}` for the whole body.

dpkms has no deletion markers. An object that loses its topic tag or
`shareable` marker simply stops appearing, so the loader cannot see it leave.
Every `fullResyncEvery` builds or hours it re-lists everything visible and
deletes the entries that did not come back. Until then a withdrawn object
stays on the site. Set `fullResyncEvery: { builds: 1 }` to re-list every build.
Changing `url`, `topics` or `statuses` clears the cache.

## Failures

- 401 or 403: the build fails, naming the environment variable.
- A missing key fails the build the same way.
- 429: waits for `Retry-After` (at most `maxRetryAfterSeconds`), retries up to
  `maxRetries`; beyond that it counts as an outage.
- Unreachable instance, timeout, 5xx: a warning is logged, cached entries and
  the cursor are kept, the build continues. `strict: true` fails instead. A
  fresh CI checkout has no cache, so persist `node_modules/.astro/` between builds if the
  site must survive an outage.
- A resync that cannot finish deletes nothing.

## Develop

    pnpm install && pnpm test && pnpm typecheck

`pnpm test` includes a real `astro build` of `test/fixture` against a local
fixture server (no network).

## License

MIT. The loader is MIT-licensed so any Astro site can use it; the rest of the ctxt repository keeps its own license.
