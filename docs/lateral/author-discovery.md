# Author discovery

Lateral discovery surfaces the author's profile of any captured page,
once, when the author is not already in knowledge.

## Flow

1. **Capture.** `url_fetcher` and `ibr_fetcher` run `authorx.Extract` on
   the HTML they already fetched (JSON-LD, schema.org microdata,
   `rel=author`, `meta author` / `article:author` / `citation_author` /
   `twitter:creator`, GitHub owner). Authors land in draft metadata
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
expired id restarts from now, a refused credential stops the daemon.

The daemon records outcomes on the instance through its API, never the
database, for author-profile candidates only (no scoring stage yet):

- the author is not an entity: `ctxt lateral candidate add` (POST
  `/api/v1/lateral/candidates`, owner only) stores a probationary
  `lateral_candidate` with a `discovered_by` edge, once per identity key;
- the author is an entity: `ctxt lateral candidate add --refers-to
  <slug>` writes a `refers_to_canonical` edge and nothing else.

"Is the author an entity" is `ctxt entity list --identity-key <key>`
(`GET /entities?identity_key=`), same visibility as every entity read.
An entity carries an identity key only through promotion: `ctxt lateral
candidate promote <id>` (POST `/api/v1/lateral/candidates/{id}/promote`,
owner only) creates the entity (slug from the key, namespace the
candidate type) and sets the key; no entity create or update sets it.
The key is stored in `entities.identity_key` (nullable, uniquely
indexed).

## Page head from ibr

`ibr_fetcher` asks the ibr daemon for the page head with the task
(`"head": true`), keeps it as `ibr_head` in the object metadata and
reads authors from it ahead of the extracted content. A daemon without
the `head` field, or a head that carries `error`, adds nothing.

## Per strategy

| Strategy | Author candidate | Source | Network fallback |
|----------|------------------|--------|------------------|
| youtube | `yt_channel` (`handle_<h>` or UC id) | microdata `itemprop=author` | yes (opt-in) |
| arxiv | `arxiv_author` (`/a/<slug>.html`) | `citation_author` | yes (opt-in) |
| medium (parent) | `medium_author` | `rel=author` / JSON-LD profile link | yes (opt-in) |
| substack (post) | `substack_author` | profile link to `substack.com/@h` | no |
| linkedin | `linkedin_profile` | JSON-LD / profile link | no |
| x | `x_profile` | `twitter:creator` on x.com / twitter.com | never (x.go rule) |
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
`internal/lateral/authorx/testdata/cassettes/`. Re-record with
`XRR_MODE=record go test ./internal/lateral/authorx/`; replay is the
default and never touches the network. Recordings keep status,
Content-Type and the body without inline scripts (except JSON-LD) or
styles; no request header is stored.
