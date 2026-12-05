# ADR-089 – Topic Subscriptions on the Owner's Instance

> **Status:** Accepted (2026-12-05; D1–D7 settled by the owner, D8–D10 minor, §4–§8 settled by the owner; D5 amended 2026-12-05, see Amendment)
> **Date:** 2026-12-05
> **Author:** jadb
> **Applies to:** dPKMS, ctxt
> **Depends on:** ADR-079 (authentication methods and principals), ADR-080 (sharing and per-viewer visibility)
> **Extends:** ADR-064 (federation; still Proposed)
> **References:** ADR-074 (same-owner device sync), ADR-077 (ctxt is a pure API client), ADR-082 (PACT admission), ADR-083 (steward access)

---

## Context

The goal is to use dpkms as a newsletter-style distribution channel. A reader registers themselves, for example from the signup form of a personal blog, and pulls curated knowledge limited to the topic or topics the server is configured to distribute to them. Different registrant groups (blog readers, customers) get different topic sets. A subscriber pulls with the ctxt client, MCP or the HTTP API, or their own dpkms instance syncs the topic.

Finished posts stay on the blog's Atom and RSS feeds. This channel carries the raw and machine-readable material behind them. Email digests and announcements stay in the external mailing-list tool.

### What exists (verified 2026-12-05 on `next` @ 63ba625a, probe below)

| Piece | State |
|---|---|
| Person principals, audiences, share policies (RSQL data filter, field projection), grants, storage-level enforcement, leak suite | Built (ADR-079, ADR-080) |
| Invite: owner-minted, single-use, expiring (7 days), hashed at rest, may name one audience; redeeming creates a person principal and a session (`internal/auth/ticket.go`) | Built |
| Invite and sign-in-link redemption as unauthenticated routes outside the auth chain, rate limited per client address (`LimitByAddr`, 10 per minute) | Built |
| A reader session mints its own API key (`POST /self/keys`, `write:self`) | Built |
| Resumable pull: `GET /objects?changed_after=<seq>`, viewer-scoped, with `next_changed_after` cursor | Built |
| `POST /find` (FTS, vector) open to every viewer; `GET /search` (RSQL) and entity routes closed unless the policy lists the capability | Built |
| Email delivery of links | Not built. ADR-079 sketches `server.auth.links.email`, absent in code. The only SMTP config is `security.alerts.smtp` (host, port, from, one fixed `to`; no credentials) |
| Self-registration, signup ticket, topic declaration in config | Not built |
| Per-principal read limits | Not built (only sign-in ceremonies are limited) |
| Reader leaving without the owner | Not built (owner revoke, or the reader deleting own keys and sessions) |
| Federation push filtered by policy; federation pull | Not built. Push replicates everything; `PullSyncer.Pull` returns `ErrPullNotImplemented` |

### Probe

`internal/server/http/topic_reader_probe_test.go` drives the flow in-process with the ceremony fixture: audience `topic-a`, policy `data: "tag==topic-a"`, grant, invite into the audience, redeem, then pull as the reader. Result on m3 (`go test -tags fts5 ./internal/server/http -run TestTopicReaderPull`): pass.

What matches the code-read:

- The reader sees exactly the `topic-a` object through the change-order list and through `POST /find`; the `topic-b` object and an untagged object are 404 on direct fetch and absent from list and search.
- The same reader mints its own API key from its session and pulls identically with a bearer key. No new code is needed for reader keys.

What differs from, or adds to, the code-read:

1. `GET /search` (RSQL mode) answers 403 `NOT_SHARED` unless the policy lists `search:rsql`. `POST /find` is open. Reader documentation points at `/find`.
2. A field projection that omits `content` returns objects with an empty `raw_content`. A topic that distributes raw material must list `content` (and `*` projection keys are per type).
3. `next_changed_after` is a position in the store's whole change order, so a restricted reader learns how many changes preceded its last visible row. The existing leak suite pins this as the one accepted gap. On an instance that also holds private captures the cursor reveals how many changes (of any kind) the instance has seen; the count carries no content. It stays recorded here.
4. The invite ceremony requires `server.auth.sign_in` to list `invite`. The probe fixture enables it.
5. The SMTP config the plan counted on is the alert sender's, not a general mailer (see the table).
6. The events stream connected (200) but the probe generated no frame, so its per-viewer filtering is evidenced by the leak suite (`routeEvents`), not by the probe.

The sharing, auth and leak packages pass on the branch (`./internal/sharing/...` and `./internal/auth/...` green on m3).

---

## Decision

**A topic is an audience plus a share policy, declared in server config. Readers register themselves through a public, rate-limited signup route that takes an email and a multi-use signup ticket, verifies the email with a link, and places the new person principal in the ticket's audience or audiences. Subscribers pull with the existing viewer-scoped read API. Distribution runs on the owner's own instance; topic policies and exclusions bound what a subscriber can see.**

### 1. Settled by the owner (2026-12-05)

| # | Decision |
|---|---|
| D1 | Native work inside dpkms. No separate bridge service. |
| D2 | Subscribers pull raw material and machine-readable knowledge, scoped by topic per audience. Finished posts and digests are out of scope. |
| D3 | A topic is an audience plus a share policy (`data: "tag==<topic>"`, field projection), declared in server config. |
| D4 | Registration uses a multi-use signup ticket bound to one or more audiences. A public signup route takes email and ticket and sends a verification link through the SMTP relay. Unsubscribe is a self-revoke: the reader leaves the audience. |
| D5 | ~~The publisher runs as a dedicated instance holding curated content only, never a personal store.~~ Amended: distribution runs on the owner's own instance. A topic policy is the topic tag AND NOT the excluded profiles, sources, tags and classes (`server.topics.exclude`, per topic `exclude`), and `server.topics.require_tags` (an allowlist marker), so an object that picked up a topic tag by auto-tagging in a private capture stays unshared. |
| D6 | Out of scope: email digests and announcements (external mailing-list tool), outbound RSS or Atom, anonymous public read (the blog carries those). |
| D7 | Blog signup contract: the blog form sends email and topic slug or slugs. Topic slug equals the blog tag slug. |

### 2. Minor choices, decided here

| # | Choice |
|---|---|
| D8 | **Topic config shape.** `topics:` is a list of `{slug, audience?, fields?, capabilities?, groups}` under `server.topics.items`. `slug` is the blog tag slug and must satisfy the audience-name rule. At start dpkms reconciles each topic into an audience, a policy and a grant, all named `topic-<slug>`; a removed topic's grant is revoked and its audience kept (members stay, nothing is shared). The default policy is `data: "tag==<slug>"`, fields `*` (all fields incl. `content`), capabilities `search: [fts, vector]`. `groups` maps a registrant group name (`blog`, `customers`) to the topic set a signup ticket of that group may carry. |
| D9 | **Signup route and codes.** `POST /ui/auth/signup` next to the existing ceremony routes, same router group as the invite redemption. Request `{email, ticket, topics: [slug…]}`; response always `202` with an identical body whether the email is new, known or refused (no enumeration). Errors that are not enumeration, such as malformed JSON, are `400 INVALID_REQUEST`; limiter is `429 RATE_LIMITED`. Verification link `…/ui/auth/verify#t=<secret>` (secret in the fragment, as invites). |
| D10 | **Read limits.** A per-principal token bucket on `read:objects`, `read:mcp` and `/events` connection count, default 60 requests per minute and 2 concurrent streams per non-owner principal, configurable under `server.limits.reader`. Owner exempt. A refusal is `429 RATE_LIMITED` with `Retry-After`. |

The ticket itself is not a secret: the blog form embeds it in a public page. It only names which audiences a signup may join. The verification email is the proof of control of the address. Everything else in §3 is built on that.

### 3. Shape

1. **Signup ticket** (new ticket kind `signup`): multi-use, optional expiry, optional maximum redemptions, revocable by the owner, hashed at rest like other tickets, payload `{group, topics: [slug…], approval}`. Minted by the owner (or by config for the blog group). Redemption never spends the ticket; it creates a pending signup.
2. **Signup** stores a pending record `{email_hash, ticket_id, topics, created_at}` and sends the verification link. Nothing else exists for the person until verification.
3. **Verification** (single-use, 24 hours) creates the person principal (display name from the email local part), adds it to the audiences of the requested topics that the ticket permits, binds a link identity and mints a session, exactly the invite redemption path. The reader then mints its own API key for pulls.
4. **Unsubscribe** is `DELETE /self/subscriptions/{topic}` (leave one audience) and `DELETE /self` (delete the account); both under `write:self`, so a reader never needs the owner.
5. **Pulling** uses the existing API: `GET /objects?changed_after=` for incremental, `POST /find`, MCP, the ctxt client. Per-reader limits (D10) bound it.
6. **Leak suite.** Every new route lands with its case in `internal/sharing/leaktest` before it merges: a subscriber of topic A never sees topic B or an untagged object, through objects, search, events, MCP and federation, as the suite's registry test already enforces for read routes.

---

## Decisions on the signup surface, approval and federation (owner, 2026-12-05)

### 4. Signup route

Signup is a third ceremony beside invite and sign-in-link redemption (ADR-079 §3): an open route, per-address rate limit, no auth chain, identical answers. It is mounted only when `server.topics` is non-empty and `server.auth.sign_in` lists `signup`; otherwise it is 404, so an ordinary personal instance never exposes it. ADR-079 §3 lists it as a ceremony.

### 5. Abuse controls

The ticket is public, so it is not the control. The controls are:

- double opt-in: nothing exists for a person until the emailed link is followed;
- the per-address limiter of the other ceremonies;
- a per-email cooldown: one verification mail per address per hour;
- a cap on pending signups per ticket (default 500) and an optional cap on redemptions;
- a global outbound mail budget per hour (default 100); beyond it signup answers the same 202 and sends nothing;
- a bot challenge, configurable now. `signup.challenge` selects a provider; the default `disabled` requires no token. One adapter exists, `turnstile`, a plain HTTPS `siteverify` call using the standard library only. The challenge sits behind a one-method Go interface (verify the token from the signup request, return ok or an error), so another provider is one adapter. The provider secret is a secret reference, as other config secrets are. A failed challenge answers the same 202 as every other outcome and sends nothing.

### 6. Approval and bindable audiences

Approval is configurable: each signup ticket carries `approval: auto | manual`, and `server.topics.default_approval` is the server-level default (`manual` when unset, fail closed). `auto` places the verified person in the ticket's audiences at once. `manual` creates the person with no audience until the owner adds them (`ctxt share audience add`, or the sharing page); the owner is the only approver, so no approval-queue entry is filed. A person with no grant reads nothing, and `whoami` shows no sharing. A signup ticket may bind only audiences that `server.topics` declared (`topic-<slug>`), never an owner-created audience such as `colleagues`.

### 7. Federation

- A subscriber's own instance pulls as an ordinary viewer with a person API key obtained at signup: `GET /objects?changed_after=` and the object routes. No peer principal and no new federation endpoint; viewer scoping is the only enforcement point.
- Pull cannot carry deletions or retractions. Subscriber documentation says so, and the pull implementation must not claim otherwise.
- Policy-filtered push is dropped: a viewer-scoped pull makes it unnecessary, and no stated requirement asks for a publisher-to-peer mirror.
- Pull is sequenced after the federation correctness work (watermark-incremental push, tombstones, entitlement leases) and the PACT adoption of federation peers. No federation code ships with the subscription path.

### 8. Mailer config

Verification mail uses a new block, separate from `security.alerts.smtp`, at the place ADR-079 sketched:

```yaml
server:
  auth:
    sign_in: [invite, link, signup]
    links:
      verify_ttl: 24h
      email:
        host: smtp.example.net
        port: 587
        username: ""
        password: ""        # secret
        from: "Publisher <noreply@example.net>"
        starttls: true
  topics:
    default_approval: manual
    signup:
      challenge: { provider: disabled }      # disabled | turnstile
      max_pending_per_ticket: 500
      mail_budget_per_hour: 100
    items:
      - slug: llm-notes
        groups: [blog]
```

(The `topics:` list of D8 sits under `server.topics.items`.) Absent `links.email` means signup is refused at start when `signup` is listed.

---

## Rationale

Reusing the invite and session path means a signup is the invite path with the owner's hand replaced by an email check; the pieces that must be right (hashed tickets, atomic redemption, session binding, audience membership) are already tested. Declaring topics in config keeps the publisher reproducible from one file and makes "what does this instance distribute" auditable. Enforcement stays in the storage-level visibility of ADR-080, so a topic cannot widen by a signup-route bug alone: a person with no grant reads nothing.

### Alternatives considered

- **External bridge** (blog backend plus owner-minted invites): rejected by D1.
- **Anonymous public read of topic content**: rejected by D6; the blog carries public reads.
- **One audience for all subscribers, topics as tags in the subscriber's filter**: rejected. Per-topic audiences let one reader hold topic A and a customer hold topic B with different field projections, and make unsubscribe one membership row.

## Consequences

### Positive

- A subscriber is an ordinary viewer, so the existing leak suite, backstop and audit apply unchanged.
- Reader keys, change-cursor pull, `/find` and MCP need no new code.
- Distribution on the owner's own instance needs no second deployment or content copy. The cost is that the leak guard is the policy: a subscriber sees an object if and only if it carries the topic tag and matches no exclusion.

### Negative

- A public route that sends mail exists, with the abuse surface of §4 and §5.
- A pull-based subscriber cannot learn of retractions until the federation correctness work lands (§7).
- `next_changed_after` reveals how many changes preceded the reader's last visible row (probe finding 3).

### Amendment (2026-12-05): the owner's instance, exclusions

The dedicated-instance decision (D5) was never the owner's. Distribution runs on the owner's own dpkms, limited by topic share policies. Auto-tagging can attach a topic tag to a capture from a client or private context, so a tag alone is not a safe boundary.

- `server.topics.require_tags` (every topic) and each item's `require_tags` are an allowlist marker: a topic shares only objects carrying its slug AND every required tag (for example `shareable`, added by a curation step after a sensitivity filter). Until the marker is on an object, nothing is visible.
- `server.topics.exclude` (every topic) and `server.topics.items[].exclude` (one topic) take `profiles`, `sources`, `tags` and `classes`. Profiles, sources and tags match exactly.
- The topic policy is `tag==<slug>`, AND each required tag, AND NOT each listed profile, source and tag; the listed classes become the policy's `exclude_classes`, which also remove parts carrying them.
- Exclusions are enforced by the existing share-policy path, so the leak suite, backstop and audit apply unchanged. A test pins that a topic-tagged object in an excluded profile, source, class or tag is never visible to a subscriber by list, fetch or search.
- Values with quotes or control characters are refused at config validation.

### Neutral or considerations

- ADR-079's `server.auth.links.email` becomes real here (a general mailer with credentials, distinct from the alert SMTP); the sender code of the alert path is reused.
- ADR-064 stays Proposed.

## Implementation notes

- **Verification is an invite.** Signup mails a single-use invite link (`/ui/invite#t=<secret>`) minted by the owner principal with the topic audiences (none for `manual`); redeeming it is the existing invite path, so atomic single use, the person principal, the link identity and the session come with it. Invites gained a list of audiences.
- **Signup tickets** live in the instance key-value store (`signup/ticket/<hash>`), not a new table, so no migration; they are hashed like other ticket secrets. A mint is owner-only, like an invite. `MaxPending` caps the signups started within one verification window (holds lapse with the link); `MaxTotal` caps all signups.
- **Controls kept in process:** the per-email cooldown and the hourly mail budget live in memory and reset at restart; the per-address limiter is the ceremonies' existing one. The ticket check runs first, so bad tickets spend neither the cooldown nor the budget.
- **Cross-origin.** The blog posts from another origin, so the signup route answers CORS preflight for `server.topics.signup.allowed_origins` and refuses a browser request from any other origin; a request without `Origin` passes.
- **Read limits** apply to `read:objects` and `read:mcp` routes and `/events` for non-owner principals.
- **Reader view.** `/ui/reader` is a static page (script from `/ui/reader.js`, no inline script) over the API: topics with a leave button, what they expose, a pull-key button.
- **Reconciliation.** `server.topics.items` becomes audience, policy and grant `topic-<slug>` at start; a removed topic's grant is revoked and its audience kept.
- **Federation pull** is a separate puller, `federation.pull` entries (`name`, `url`, `key`, `interval`, `page_size`), replacing the `PullSyncer` stub. It does not touch `Syncer.Sync`, push admission or `federations[]`: the key is a person key (`POST /self/keys`), the requests are `GET /objects?changed_after=` as that viewer, and the cursor lives in the watermark store under `pull/<name>`. Pulled objects keep the publisher's id, gain a `pulled_from` metadata entry, and only a row the same entry wrote is updated. A 429 backs the entry off by its `Retry-After`; 401 and 403 are not retried. It carries no deletions: until tombstones are on the wire a withdrawn object stays at the subscriber (§7), which the subscriber quickstart states. List responses preview large content, so such an object arrives flagged `content_truncated`.
- **Build order** was: topics, read limits, signup tickets with unsubscribe, signup route and mailer, reader surface, deployment files, contract document. Federation pull followed, as the viewer pull of §7, without waiting for the correctness work: it needs none of it, and carries no retractions.

## References

- ADR-079 §2 invite links and magic links, §3 ceremonies
- ADR-080 §2 share policies, §4 storage-level visibility, §11 management surface
- ADR-064 federation (Proposed), ADR-082 PACT admission, ADR-083 steward access
