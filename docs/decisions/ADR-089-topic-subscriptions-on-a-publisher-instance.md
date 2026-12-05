# ADR-089 – Topic Subscriptions on a Dedicated Publisher Instance

> **Status:** Proposed (2026-12-05; decisions D1–D10 settled by the owner or minor; Open items O1–O5 await the owner)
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
3. `next_changed_after` is a position in the store's whole change order, so a restricted reader learns how many changes preceded its last visible row. The existing leak suite pins this as the one accepted gap. On a publisher instance holding only curated content the gap reveals little. It stays recorded here.
4. The invite ceremony requires `server.auth.sign_in` to list `invite`. The probe fixture enables it.
5. The SMTP config the plan counted on is the alert sender's, not a general mailer (see the table).
6. The events stream connected (200) but the probe generated no frame, so its per-viewer filtering is evidenced by the leak suite (`routeEvents`), not by the probe.

The sharing, auth and leak packages pass on the branch (`./internal/sharing/...` and `./internal/auth/...` green on m3).

---

## Decision

**A topic is an audience plus a share policy, declared in server config. Readers register themselves through a public, rate-limited signup route that takes an email and a multi-use signup ticket, verifies the email with a link, and places the new person principal in the ticket's audience or audiences. Subscribers pull with the existing viewer-scoped read API. The publisher is a dedicated instance holding curated content only.**

### 1. Settled by the owner (2026-12-05)

| # | Decision |
|---|---|
| D1 | Native work inside dpkms. No separate bridge service. |
| D2 | Subscribers pull raw material and machine-readable knowledge, scoped by topic per audience. Finished posts and digests are out of scope. |
| D3 | A topic is an audience plus a share policy (`data: "tag==<topic>"`, field projection), declared in server config. |
| D4 | Registration uses a multi-use signup ticket bound to one or more audiences. A public signup route takes email and ticket and sends a verification link through the SMTP relay. Unsubscribe is a self-revoke: the reader leaves the audience. |
| D5 | The publisher runs as a dedicated instance holding curated content only, never a personal store. |
| D6 | Out of scope: email digests and announcements (external mailing-list tool), outbound RSS or Atom, anonymous public read (the blog carries those). |
| D7 | Blog signup contract: the blog form sends email and topic slug or slugs. Topic slug equals the blog tag slug. |

### 2. Minor choices, decided here

| # | Choice |
|---|---|
| D8 | **Topic config shape.** `topics:` is a list of `{slug, audience?, fields?, capabilities?, groups}` under a new `server.topics` key. `slug` is the blog tag slug and must satisfy the audience-name rule. At start dpkms reconciles each topic into an audience, a policy and a grant, all named `topic-<slug>`; a removed topic's grant is revoked and its audience kept (members stay, nothing is shared). The default policy is `data: "tag==<slug>"`, fields `*` (all fields incl. `content`), capabilities `search: [fts, vector]`. `groups` maps a registrant group name (`blog`, `customers`) to the topic set a signup ticket of that group may carry. |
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

## Open items (owner decision needed before build)

Each states the options and a recommendation. Building stops here until the owner answers.

### O1. How the open signup route squares with ADR-079 ("unauthenticated requests reach only open routes")

The invite and sign-in-link redemptions already are unauthenticated routes (`/ui/auth/invite/session`, `…/sign-in/session`), but they only spend a ticket the owner issued to one person. The signup route is new in kind: anyone on the internet can make dpkms send an email to an arbitrary address and write a pending row.

- **A. Treat signup as a third ceremony** in ADR-079 §3's family: open route, per-address rate limit, no auth chain, identical answers. Add per-address and per-email-hash limits and a global send budget. Amend ADR-079 §3 to list it.
- **B. Keep the signup route off dpkms**: the blog's own backend verifies the email and then calls an owner-authenticated mint (one single-use invite per reader). Smaller dpkms attack surface, but adds a service, which D1 rules out.
- **C. Make the route available only when `server.topics` is configured and `server.auth.sign_in` lists `signup`**, otherwise 404, so an ordinary personal instance never exposes it. Compatible with A.

**Recommend A + C.** The route exists only on an instance that opts in; it reaches no data (a pending row and an email); it answers identically for every outcome.

### O2. Abuse controls on a public, multi-use ticket

The ticket is public by design, so it cannot be the control. Options for what is:

- **A. Email verification only** (double opt-in), plus the per-address limit already in `LimitByAddr`.
- **B. A + per-email cooldown (one verification email per address per hour), a cap on pending signups per ticket (default 500), a cap on total redemptions per ticket, and a global outbound mail budget per hour (default 100) beyond which signup answers the same 202 and sends nothing.**
- **C. B + a bot challenge token the blog form forwards (Turnstile or similar) checked by dpkms.**

**Recommend B**, with C as a later switch on the same route. Without the global send budget a signup flood turns the publisher into a mail-bombing relay against third parties.

### O3. What a verified-but-unapproved subscriber can see, and which audiences a ticket may bind

- **A. Auto-approve**: verification places the person in the ticket's audiences at once. Right for public blog topics.
- **B. Manual approval**: verification creates the person with no audience; the owner approves (ADR-083 approval mechanism, `approve:shares`). Right for customer topics.
- **Either way an unapproved person holds no grant: they read nothing and `whoami` shows no sharing.** (The probe confirms a member with no grant sees nothing today.)
- **Constraint (security):** a signup ticket may bind only audiences that `server.topics` declared (`topic-<slug>`), never a pre-existing owner audience such as `colleagues`. Otherwise a public ticket plus a free email address would be a path into a trusted audience.

**Recommend** ticket-level `approval: auto | manual`, `auto` for the blog group, `manual` for the customer group, and the declared-audiences-only constraint.

### O4. Federation pull: how a subscriber's own instance authenticates

ADR-064 is Proposed, its pull is a stub and ADR-082 makes a `peer` principal on a non-private instance subject to PACT admission.

- **A. Pull is an ordinary authenticated read.** The subscriber's instance holds a person API key from signup and walks `GET /objects?changed_after=` (and blobs through the object routes), importing each row as foreign-origin. No new endpoint, no peer principal, viewer scoping is the one enforcement point.
- **B. Subscriber is a `peer` principal** admitted through PACT, using a federation-specific per-viewer change feed. Fits ADR-064 and ADR-082 but depends on pact-adoption landing.

**Recommend A for the first release**, B as the later hardening. A cannot carry deletions or retractions: a reader's copy of an object the publisher later unpublishes stays. Retraction needs tombstones and entitlement leases (the planned federation correctness work), so the ADR must say so honestly in the subscriber documentation, and the pull implementation must not claim otherwise.

### O5. Interaction with in-flight federation work

Policy-filtered push edits `Syncer.Sync` in `internal/federation/sync.go`, which the planned federation correctness work also reworks (watermark-incremental push, tombstones on the wire, entitlement leases). Federation pull overlaps its tombstone and lease semantics, and the PACT adoption work changes push admission for peers.

- **A. Sequence after**: do the unfiltered subscription path (signup ticket, topics, limits, unsubscribe, signup route, reader surface, publisher deployment, blog contract) now; build push filtering and pull on top of the correctness work when it lands.
- **B. Build now behind a flag** and accept merge conflicts and a later rewrite.
- **C. Drop push filtering**, since pull (O4-A) already scopes by viewer and a publisher never pushes to subscribers.

**Recommend C for push and A for pull:** with O4-A the subscriber pulls, so a filtered push is only needed for a publisher-to-known-peer mirror, which no stated requirement asks for. Owner to confirm.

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
- The publisher instance is disposable: its database holds only curated content.

### Negative

- A public route that sends mail exists, with the abuse surface of O1 and O2.
- A pull-based subscriber cannot learn of retractions until the federation correctness work lands (O4).
- `next_changed_after` reveals how many changes preceded the reader's last visible row (probe finding 3).

### Neutral or considerations

- ADR-079's `server.auth.links.email` becomes real here (a general mailer with credentials, distinct from the alert SMTP); the sender code of the alert path is reused.
- ADR-064 stays Proposed.

## Implementation notes

Build order after the Open items are answered: signup ticket kind and config topics; limits; unsubscribe; signup route and mailer; reader quickstart and view; publisher instance deployment files; blog contract document. Federation items follow O4 and O5.

## References

- ADR-079 §2 invite links and magic links, §3 ceremonies
- ADR-080 §2 share policies, §4 storage-level visibility, §11 management surface
- ADR-064 federation (Proposed), ADR-082 PACT admission, ADR-083 steward access
