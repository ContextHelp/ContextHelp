# Author discovery

Lateral discovery surfaces the author's profile of any captured page,
once, when the author is not already in knowledge.

## Flow

1. **Capture.** `url_fetcher` and `ibr_fetcher` run the page-author
   extractor (`internal/pagemeta/authors`, no lateral dependency) on the
   HTML they already fetched (JSON-LD, schema.org microdata,
   `rel=author`, `meta author` / `article:author` / `citation_author` /
   `twitter:creator`, GitHub owner, and the post block of a logged-in X
   or LinkedIn page). Authors land in draft metadata
   (`authors`) and on the `ctxt.runtime.object.ingested` event
   (`ObjectIngestedPayload.Authors`). No extra request.
2. **Dispatch.** `lateral.EventFromBus` turns the event into a
   `CapturedEvent`; authors ride in `Hints.Authors`. The daemon
   lifecycle subscribes to the ingested event (`Discover` is a test-only
   bus shell; production runs `daemon.Lifecycle`).
3. **Strategy.** Each strategy emits the author-profile candidate for its
   platform, always with `IdentityKey` =
   `identitykey.Build(platform, EntityProfile, id)`.
4. **Identity.** `materialize.Sink` runs `identity.Resolver`: a known key
   becomes a `refers_to_canonical` edge, an unknown one a probationary
   candidate.

## Live feed and promotion

`ctxt lateral start` follows the instance's event stream (`GET
/api/v1/events`, the one `ctxt events --follow` reads) through the same
endpoint and credential selection as every command (`--follow=false`
runs without a feed). Ingested-object events carry the authors the
capture extracted; a dropped stream reconnects from the last event id, an
expired id restarts from now. A refused credential stops the daemon with
exit 5; an instance with no event stream is an error, not a retry loop.
Writes to the instance run off the stream read behind a bounded queue
(256); when the instance is slower than the stream the read waits
(backpressure) and the connection plus Last-Event-ID carry the backlog,
so no event is dropped while the daemon runs. The resume id lives in
memory only, and events already queued when the daemon stops are lost: a
restart follows from now. `--follow` defaults to true and needs an instance
the way every command finds one.

The daemon records outcomes on the instance through its API, never the
database, for author-profile candidates only (no scoring stage yet):

- the author is not an entity: `ctxt lateral candidate add` (POST
  `/api/v1/lateral/candidates`, owner only) stores a probationary
  `lateral_candidate` with a `discovered_by` edge, once per identity key;
  a second parent discovering the same key gets its own `discovered_by`
  edge to that candidate, and an add interrupted before its edge is
  completed by the next one.
  The lifecycle (state, `discovered_at`, `expires_at`) is the daemon's
  policy: the request carries it and the instance validates and stores it
  as given, with no default window (`--expires-at` on the command);
- the author is an entity: `ctxt lateral candidate add --refers-to
  <slug>` writes one `refers_to_canonical` edge and nothing else (storage
  holds one per parent and entity, and one `discovered_by` per candidate
  and parent: sqlite 084, postgres 65, covered by the postgres suite in
  CI); a repeat, or
  a writer that lost a race, answers `existing`.

"Is the author an entity" is `ctxt entity list --identity-key <key>`
(`GET /entities?identity_key=`), same visibility as every entity read.
An entity carries an identity key only through promotion: `ctxt lateral
candidate promote <id>` (POST `/api/v1/lateral/candidates/{id}/promote`,
owner only) creates the entity (slug from the key, e.g. `x.profile.jack`;
namespace the candidate type) with the key in one statement; no entity
create or update sets it. It checks first: a slug held by another entity,
or a key held under another slug, is a 409 and nothing changes; promoting
again, or after an interrupted promotion, completes without a second
entity.
The key is stored in `entities.identity_key` (nullable, uniquely
indexed).

## Auto-promotion

A candidate that two distinct posts discovered is promoted without a
manual `promote`: a profile seen in two different posts is worth keeping.
The policy is ctxt's; the instance only reports facts.

- The `candidate add` answer carries `state` (the candidate's lifecycle
  state) and `discoveries`, the number of distinct posts that discovered
  it. A post is identified by its canonical URL (the capture's `rel=canonical`
  or `og:url`, when it is a usable absolute address), else by a platform post
  id (an x.com or twitter.com status under any host alias and with any suffix
  such as `/photo/1`, a LinkedIn activity or ugcPost id), else by its URL
  without tracking parameters (some only on the hosts where they track),
  `www.`/`m.`, fragment and scheme (see `docs/api/api-rest.md`). So the same post captured again, or under two
  object ids, counts once; a deleted or discarded parent does not count.
  Candidates keep their state on the object subtype, so the list filters on
  it in storage.
- After an add, the daemon promotes when the state is `probationary` and
  `discoveries` reaches `lifecycle.promote_after_discoveries` (default 2).
  A threshold of 1 promotes on the first add; 0 turns auto-promotion off;
  a negative value is a configuration error. Any other state does nothing
  and is no error. The value is read at start, not on SIGHUP.
- Set it in a lateral config layer, or in the environment: kit's env
  layer names a key `<prefix>_<KEY>` with dots as underscores, so
  `CTXT_LATERAL_LIFECYCLE_PROMOTE_AFTER_DISCOVERIES=3` beats every file
  layer, `--lateral-config` included (it is the highest file layer). The
  scoring, lifecycle and jobs keys read `CTXT_LATERAL_<KEY>` the same way;
  the `strategies.*` gates come from the files only. A value of the wrong
  type, or a negative threshold, stops the command or the daemon with an
  error naming the variable.
- An author that is already an entity (trusted or known) never becomes a
  candidate: the resolver writes a `refers_to_canonical` edge instead, so
  nothing is counted or promoted.
- A promotion the instance refuses with 409 (a slug or identity key held
  by another entity) is logged at warn; the add and the follow loop go on.
  Any other promote failure (the instance was down) is logged and the add
  still succeeds. The daemon's sweep retries those: on the poller's
  cadence, at most once a minute, it reads up to four pages of 50 ready
  candidates (`ctxt lateral candidate list --state probationary
  --min-discoveries N`), continues from where the last sweep stopped, wraps
  around at the end of the list, and applies the rule to them. It skips a
  candidate past its `expires_at`.
- A promotion logs `lateral.candidate.auto_promoted` with `candidate_id`,
  `identity_key`, `discoveries` and `entity_slug`. An entity that was
  already there (a race, or an interrupted promotion finished) is logged
  at debug with `existing=true` and is not an auto-promotion.

The same rule is a command: `ctxt lateral candidate add --auto-promote`
(`--promote-after N` overrides the configured threshold, `--lateral-config`
adds a config layer) adds, then applies it. The command always prints the
add's answer first, `--format json` adding `auto_promoted` and
`entity_slug` after a promotion. When the promotion fails it adds
`auto_promote_error`, plus `auto_promote_conflict` for a 409, and then
exits with an error that names the candidate (exit 4 for a clash). The
daemon and the command call one function (`internal/lateral/autopromote`).
The flag is on `add` rather than a `promote --if-ready` because the add
answer already holds the facts the rule reads; `promote` takes only an id
and would need a second read of the candidate's edges.

## Page head from ibr

`ibr_fetcher` asks the ibr daemon for the page head with the task
(`"head": true`), keeps it as `ibr_head` in the object metadata and
reads authors from it ahead of the extracted content. Only the parts
extraction can use are stored (author, `article:*`, `og:*`, `twitter:*`,
`citation_*`, `profile:*` metas, the GitHub owner meta, `rel=author` and
canonical links, JSON-LD); session and request tokens, the viewer's login
and ids are dropped. A daemon without the `head` field, or a head that
carries `error`, adds nothing.

## Per strategy

| Strategy | Author candidate | Source | Network fallback |
|----------|------------------|--------|------------------|
| youtube | `yt_channel` (`handle_<h>` or UC id) | microdata `itemprop=author` | yes (opt-in) |
| arxiv | `arxiv_author` (`/a/<slug>.html`) | `citation_author` | yes (opt-in) |
| medium (parent) | `medium_author` | `rel=author` / JSON-LD profile link | yes (opt-in) |
| substack (post) | `substack_author` | profile link to `substack.com/@h` | no |
| linkedin | `linkedin_profile` | JSON-LD / profile link; on a logged-in page, from the page's own structure with no language text: the post's reactions bar (`data-testid` ending in the URL's `urn:li:activity\|ugcPost\|share:<id>`, or the page's only reactions bar when the URL has no id) leads to the lowest ancestor holding a profile link outside the comment subtrees (`replaceableComment_`, `data-id urn:li:comment`) and no navigation; the actor is its first avatar profile link (a repost header's text link is skipped). Fallbacks: the `update-card-focus` container, then, last and English-only, a heading starting with "Feed post". Comments and the navigation are never credited | no |
| x | `x_profile` | `twitter:creator`; on a logged-in page the handle of a `/<h>/status/<id>` URL, else the author of the article whose status link matches the page's status inside `main` (never the viewer's avatar, never a parent post in a thread); `ProfilePage` JSON-LD names a profile's owner. Known limits: a URL handle of `web` or a reserved route is not a handle, and a renamed account keeps the handle the page shows | never (x.go rule) |
| github | `owner_profile` (already from the URL) | URL owner | no |
| wikipedia, google | none: no individual author | | |
| beehiiv | none: no author profile pages | | |

A name without a profile handle or link yields no candidate.

## Network fallback

Off by default. `strategies.author_lookup.enabled: true` makes
`lateral start` pass a safefetch-guarded `authorx.HTTPResolver`; it is
used only for youtube, arxiv and medium, and only when the capture
carried no author. A non-2xx page (Medium answers non-browser clients
403) yields no author.

## Tests and cassettes

Extractor and fetch-step tests replay real pages recorded with xrr under
`internal/pagemeta/authors/testdata/cassettes/`. Re-record with
`XRR_MODE=record go test ./internal/pagemeta/authors/`; replay is the
default and never touches the network. Recordings keep status,
Content-Type and the body without inline scripts (except JSON-LD) or
styles; no request header is stored.

The logged-in X and LinkedIn pages are excerpts under
`internal/pagemeta/authors/testdata/recordings/`: the real recorded post
blocks inside a built frame (the navigation holds a neutral viewer
placeholder, an X thread has a placeholder parent post), so the tests
prove the viewer and the parent are never credited. The frame is built;
the post blocks are real.
