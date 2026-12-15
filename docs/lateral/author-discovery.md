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
   `CapturedEvent`; authors ride in `Hints.Authors`. `Discover` and the
   daemon lifecycle both subscribe to the ingested event.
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
(256); when the instance is slower than the stream the overflow is
dropped with a warning. `--follow` defaults to true and needs an instance
the way every command finds one.

The daemon records outcomes on the instance through its API, never the
database, for author-profile candidates only (no scoring stage yet):

- the author is not an entity: `ctxt lateral candidate add` (POST
  `/api/v1/lateral/candidates`, owner only) stores a probationary
  `lateral_candidate` with a `discovered_by` edge, once per identity key.
  The lifecycle (state, `discovered_at`, `expires_at`) is the daemon's
  policy: the request carries it and the instance validates and stores it
  as given, with no default window (`--expires-at` on the command);
- the author is an entity: `ctxt lateral candidate add --refers-to
  <slug>` writes one `refers_to_canonical` edge and nothing else; a
  repeat answers `existing`.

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
| linkedin | `linkedin_profile` | JSON-LD / profile link; on a logged-in page, the first profile link inside the post's "Feed post" container (never the navigation's, never a comment's) | no |
| x | `x_profile` | `twitter:creator`; on a logged-in page the handle of a `/<h>/status/<id>` URL, else the author of the article whose status link matches the page's status inside `main` (never the viewer's avatar, never a parent post in a thread); `ProfilePage` JSON-LD names a profile's owner | never (x.go rule) |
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
