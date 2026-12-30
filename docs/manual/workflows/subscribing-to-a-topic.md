# Subscribing to a topic

A publisher instance distributes curated knowledge by topic. You register
once with your email, confirm it, and then pull the topics you were given:
with the ctxt client, over MCP, over the HTTP API, or into your own dpkms.
You only ever see objects tagged with your topics.

## Register

The page that offers the topic (a blog's signup form) posts your email to
the publisher. A confirmation link arrives by email. Open it in a browser:
it works once, expires after a day, and signs you in.

Some topics are approved by the publisher first. Until it approves you,
you are signed in and see nothing. `GET /api/v1/self/subscriptions` lists
the topics you hold.

## Get a key

A browser session is for the web UI. For the client, MCP and scripts, mint
your own API key with the button on the signed-in page `/ui/reader` (it
calls `POST /api/v1/self/keys`). The key is shown once. It sees exactly what your session sees.

## Pull

Incremental, resumable pull of everything new in your topics:

    GET /api/v1/objects?changed_after=<cursor>&status=all&limit=100
    Authorization: Bearer <key>

Start at `changed_after=0`; each page answers `next_changed_after`, the
cursor for the next call. The cursor is a position in the publisher's
whole change order, so it can advance by more than the rows you receive.

Search with `POST /api/v1/find` (`{"query": "...", "mode": "fts"}`).
`GET /api/v1/search` (RSQL) and entity routes answer 403 unless the
publisher's topic opens them.

With the ctxt client, add the publisher as a named `server.urls` entry in
your ctxt config, with your key as its token:

    server:
      urls:
        - name: publisher
          url: https://publisher.example.net
          token: <key>

then select it per call with `--instance` (or `CTXT_INSTANCE`), or make it
current with `ctxt instance use publisher`:

    ctxt --instance publisher find "your query"

MCP: connect your agent to `https://publisher.example.net/api/v1/mcp` with
the key as a bearer token. The mount answers only when the topic's policy
sets `mcp: true`.

## Sync into your own instance

Your own dpkms can pull the topic for you. It pulls as an ordinary
viewer with the key above, not as a federation peer, so the publisher
shows it exactly what your session sees, projected to the fields the
topic grants. Add the publisher to `federation.pull` in your config:

    federation:
      pull:
        - name: publisher
          url: https://publisher.example.net
          key: <key>
          interval: 15m
          page_size: 100   # optional

Each entry reads `GET /api/v1/objects?changed_after=<cursor>` on its
interval and stores what arrives. The cursor is kept in your instance
(under `pull/<name>`), so a restart resumes where it stopped and an
object is stored once; an object the publisher edits is updated in
place. Pulled objects carry a `pulled_from` metadata entry naming the
publisher, the entry and the publisher's object id. An object already in
your instance that did not come from this entry is never overwritten.
What arrives is embedded with your own model, so semantic search finds it
shortly after the pull ([details](../operations/embeddings.md#objects-from-another-instance)).

The puller backs off when the publisher answers 429 (it waits the
`Retry-After`, or the interval when that is longer) and does not retry a
refused key: a 401 or 403 is logged each interval until you replace the
key. Objects too large for a list response arrive as a preview flagged
`content_truncated`.

## Limits

Reads are rate limited per key (default 60 a minute, 2 open event
streams). A 429 carries `Retry-After`.

## What pull does not do

Pull copies what is visible now. Deletions and retractions on the
publisher are not carried yet, whether you pull by hand or with
`federation.pull`: it does not tell you when the publisher withdraws an
object or ends your access, and your copy stays until you remove it.
Withdrawals will travel once tombstones exist on the wire.

## Leave

    DELETE /api/v1/self/subscriptions/<topic>   leave one topic
    DELETE /api/v1/self                         delete your account

Both take effect at once. Mail digests and announcements come from the
publisher's mailing list, not from this channel; unsubscribe from those
there.
