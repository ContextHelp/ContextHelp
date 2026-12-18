# Workflow: Share Your Network with Colleagues and Partners

## Goal

Share part of what your dpkms instance holds with people you invite, from your own instance, without an external identity provider. The first case this is built for: a contact network shared with work colleagues without phone numbers or email addresses, and with partners who get the contact details but never your personal notes.

Three things decide who sees what:

- An **audience** is a named group of principals, such as `colleagues` or `partners`. A person can be in several, and a membership can expire.
- A **share policy** is a named, versioned YAML document: the data filter objects must match, the content classes it excludes, the fields it renders per type and the capabilities it opens.
- A **grant** gives an audience a policy, with an optional expiry. Grants are the only thing that gives a non-owner any data.

The owner sees everything and pays nothing for it. Everyone else sees nothing until a grant applies to them.

## Prerequisites

- A protected or public instance (`server.access`), with `server.public_url` set so invite links point somewhere people can open.
- ctxt configured with the owner's API key: every `ctxt share` command calls the instance over the API and needs `admin:shares`, which only the `admin` role holds.
- Contacts ingested after the contact ingest change: email, phone and address live in metadata, never in the text, and the vCard note is a separate part with the `personal` class. Contacts stored before it are re-ingested.

## Quick start: the contact case

Install the two built-in policies, create the two audiences, grant each one its policy, then invite one person into each.

```bash
ctxt share template install colleagues-network
ctxt share template install partners-network
ctxt share audience create colleagues
ctxt share audience create partners
ctxt share grant colleagues colleagues-network
ctxt share grant partners partners-network --expires 90d
ctxt share invite --name "Sam Colleague" --audience colleagues
ctxt share invite --name "Dana Partner" --audience partners
```

Each invite prints a single-use link. Whoever opens it becomes that person, lands in the audience named by `--audience`, and the audience's grants apply from their first request. `ctxt share audience list` shows who is in what; the web UI shows the same under **Sharing**.

## Audiences

```bash
ctxt share audience create partners
ctxt share audience add partners prn_01J... --expires 90d
ctxt share audience remove partners prn_01J...
ctxt share audience list
```

A name is a lowercase slug, unique on the instance. Adding a principal that is already a member replaces its expiry. The owner joins no audience, and a suspended or revoked principal is refused. `list` prints every audience with its members and their expiry; `--format json` carries every field, grant ids included.

Members and grants can both expire, and so can invites and keys. Whichever ends first ends the view.

## Share policies

A policy is the YAML document of ADR-080. This is the built-in `colleagues-network`:

```yaml
name: colleagues-network
data: "type==contact;tag=in=(work,client)"   # RSQL; what an object must match
exclude_classes: [personal]                   # objects and parts with these classes are gone
fields:
  contact: [title, org, role, tags, city]     # rendered fields, per type
  "*": [title, summary, tags, created_at]     # every other visible type
redact:
  mask: [email, phone]                        # email | phone | ip, masked in visible text
  style: category                             # category ("[email]") | partial ("s…@acme.com")
capabilities:
  search: [fts, vector]                       # graph | fts | vector | rsql
  entities: true
  export: false
  mcp: true
```

### Masking

`redact` masks personal values written in the text a viewer sees: the body, title, summaries, sections, metadata, a highlight's quote, the rebuilt contact card, search snippets, MCP results and event payloads. Three categories can be masked:

| Category | What is detected | Partial style |
|---|---|---|
| `email` | email addresses | first letter and domain: `s…@acme.com` |
| `phone` | phone numbers in international form without spaces (`+442079460958`) and US form (`+1 415 555 0134`, `(415) 555-0134`) | none: shows as `[phone]` |
| `ip` | IPv4 and IPv6 addresses | none: shows as `[ip]` |

Detection uses the redaction library's Presidio rules. A value the rules do not recognise (a phone number written with spaces in another national format, for example) is shown as written.

- `style: category` (the default) shows `[email]`, `[phone]`, `[ip]`. `style: partial` shows an email as `s…@acme.com`; a phone number or an IP address has no partial form and shows as its category.
- `reveal` lists categories shown anyway. It wins over `mask` for the same category.
- A policy that names any other category is refused. `address` is refused with its own error: no rule detects a postal address reliably, and a mask that silently does nothing would be a false promise.
- With several grants, a category is masked in an object only when every grant covering that object masks it. Search is stricter: a value is a search term for a viewer only when none of its grants masks the category.
- Masking depends on detection, and detection can miss values. Content that must never reach a viewer goes behind a class (`exclude_classes`) or out of `fields`, not behind a mask.

`capabilities.events` is deprecated. It still parses, so existing policies load, but it opens and closes nothing: the event stream (`GET /api/v1/events`) shows a viewer the object events it may read, whatever the key says. Setting it logs a warning once per policy. Remove it. See [Listen for events](event-listener.md).

```bash
ctxt share template list
ctxt share template install partners-network
ctxt share policy create colleagues.yaml        # or pipe YAML on stdin
ctxt share policy show colleagues-network       # YAML, with id and version in a comment
ctxt share policy edit colleagues-network colleagues.yaml
ctxt share policy list
```

The instance validates every document and refuses one that does not parse, naming the field: `data: field "mention" reaches across objects and is refused in a policy`. The data filter may use `type`, `subtype`, `tag`, `profile`, `class`, `source`, the date fields and `metadata.<key>`; `mention` and `related` are refused because they reach other objects. Every edit bumps the version and the document keeps its name: a policy is never renamed through an edit. A template installs once; a second install is refused so an edited policy is never reset.

`policy show` prints a document `policy edit` accepts as is, which makes a sed pipeline the quickest edit.

## Grants

```bash
ctxt share grant partners partners-network --expires 30d
ctxt share revoke grt_01J...
```

A grant binds one audience to one policy. An object is visible to a viewer when any of its grants matches it and that same grant's exclusions do not remove it; the viewer sees the union of the fields the matching grants allow. Exclusions are per grant: `exclude_classes` in one grant does not hide what another grant shows. A revoked grant stops applying at once and stays on record.

## The ceiling

```bash
ctxt share ceiling prn_01J... --deny-classes personal
ctxt share ceiling prn_01J... --deny-classes ""
```

A ceiling lists the content classes a principal may never see, whatever its grants say. It is the answer to a partner who is also a colleague: both views apply, and `personal` still never does. An empty value clears it.

## Keys narrow, never widen

An API key can be bound to a share policy. The key then sees the intersection of its principal's view and that policy, which is how an assistant's key stays narrower than the person it acts for. A principal binds its own keys through `PUT /api/v1/self/keys/{key}/policy` with `{"policy": "<name>"}`; the owner binds anyone's through `PUT /api/v1/share/keys/{key}/policy`. An empty policy unbinds. An admin other than the owner can bind another principal's key too. Unbinding it or loosening its policy waits for approval, like any other widening change.

## Invite into an audience

```bash
ctxt share invite --name "Dana Partner" --audience partners
```

The link works once and expires after 7 days unless `--expires` says otherwise. Accepting it creates the person, puts them in the audience (added by you, with no expiry) and signs their browser in. An invite minted without `--audience` creates a person who sees nothing until you add them somewhere. If the audience is gone by the time the link is opened, the link is spent and nobody is created: mint a new one.

Only the owner can mint an invite: whoever opens it becomes a new principal, in the audience it names. For now any other admin gets 403 `CREDENTIAL_FOR_OTHER_PRINCIPAL`.

## The web UI

An admin's browser session holds `admin:shares`, so the owner sees a **Sharing** page with the same operations: audiences with their members, policies with their version, grants with their expiry, and a template to install. The page is hidden from everyone else.

A shared viewer sees a banner above every page, `shared by <owner> · <policy>`, naming who shares with them and the policies in force. It comes from `GET /api/v1/whoami`, which reports `shared` for a non-owner principal that at least one grant applies to, when its key holds `read:system`. A key narrowed to other scopes, such as `read:objects`, learns who it is and gets no banner.

## Preview what a viewer sees

```bash
ctxt share preview --as colleagues-network show <object-id>
ctxt share preview --as prn_01J... find "sarah"
ctxt --as partners-network list --type contact
```

The owner can run any read command through another viewer's view: a principal id or a share policy name. The instance answers exactly what that viewer would get, through the same projection, the same checks and the same audit, so you can check a policy before the invite goes out. `ctxt share preview` runs one read command; `--as` on any read command does the same. Only the owner may preview, and only routes that read: a write sent with `--as` is refused. A policy name previews the policy on its own, as if it were the viewer's only grant; a principal id previews that person's full view, grants, ceiling and all. A key's own narrowing cannot be previewed this way, since a key is not a principal; preview the policy the key is bound to instead. Every preview is written to the read audit as your request, with the viewer named.

## Audit who read what

```bash
ctxt share audit --object <object-id>
ctxt share audit --principal prn_01J... --since 7d
ctxt share audit --decision denied --checks
```

Every shared-viewer request leaves exactly one entry – answered or refused, it doesn't matter. Think of it as a receipt: who asked, through which credential, on which route, under which policy versions, what the answer carried, the decision, the checks behind that decision in the order they ran, and a digest of the operation.

The decision lands in one of three states: allowed, denied, or deferred. Denied means a check stopped the request cold – a missing scope, a route closed to shared viewers, a viewer no grant applies to, or the backstop refusing an answer on a strict instance. Deferred means the instance couldn't decide and failed closed: the backstop couldn't read the response, so it shut the door. An allowed entry can still carry a failing backstop check – that's what happened when the backstop stripped something out of the answer before it went through.

Each check gets an outcome: PASS, FAIL, UNKNOWN, or NOT_APPLICABLE. Behind each outcome sits a stable reason code – `scope_missing`, `owner_only`, `capability_missing`, `no_applicable_grant`, `hit_refused`. The checks themselves run in order: `authn` (named after the method that admitted the request – `authn.api_key`, for example), then `scope`, `view_as`, `route_access`, `share_policy`, `deny_class`, and `backstop`. When a check refuses, the list ends there. Every check the request never reached is simply absent – never recorded as a PASS. NOT_APPLICABLE means the check ran and found nothing to decide: a route that read nothing through the viewer's grants, or a principal with no deny-class ceiling.

The operation digest is a SHA-256 over the method, the route template, and the sorted query, path, and request parameters – written `v1:sha256:<hex>`. Same operation, same digest, regardless of what order the parameters arrive in. The values are hashed and never stored. A value with few possibilities can be confirmed by guessing. Treat the digest as an identifier, not a secret. Version 1 doesn't cover the request body – two requests that differ only in their body share a digest. For a streaming call, the digest covers the method alone. On gRPC, fields that carry a body (bytes fields, `content`, `body`, `raw_content`, `text_content`, and any string over 256 bytes) are left out, as REST leaves the body out.

A stream's entry is written when the stream ends, stamped with the time it started, and the process dying mid-stream loses it. Its share policy is NOT_APPLICABLE with the reason `stream_filtered`, since the stream filters each frame for the viewer; on gRPC its backstop checks come before the share policy and ceiling. A revocation that ends a stream early leaves no entry of its own. A request elevated into a steward grant never opens the event stream: `route_access` fails it with the reason `steward_no_stream`.

The authority's provisioning routes (`/bos/v1`) leave an entry too: the authentication and the authority check, nothing else.

Two categories never make it into the log. Requests with no credential, or a bad one, aren't recorded – nobody is accountable for them, and an unauthenticated flood must not grow the table. Those land in security events instead. A request the session guard refuses, or one whose viewer could not be resolved after authentication, is refused before the entry opens and is not recorded either, like the browser rules for a session cookie. Your own requests aren't logged either, refused or not, with one exception: previews. Refusals are buffered and written alongside everything else, so a burst of them never makes a request wait on the store.

`--object` asks who saw one object. `--principal` asks what one viewer read. `--decision denied` lists who was refused and by which check. `--checks` prints the full list of checks behind each entry. `--since` takes a date, an RFC 3339 time, or a duration such as `7d`.

The API behind it is `GET /api/v1/share/audit`, under `admin:audit`. It takes the same filters: `principal`, `object`, `decision`, and `since`.

Entries are buffered and written in batches by one goroutine, so a read never waits on the writer. Entries still in the buffer when the process dies are lost; everything written before them is safe. Object ids are kept for `sharing.audit.retention` (`2160h`, 90 days, by default) and pruned by `dpkms housekeeping run`; the entries and their counts stay.

Requests made under a steward grant are the exception. Each one is written to the audit before its answer leaves, never buffered, with the grant it was made under and a `steward_grant` check (`grant_active`, or the reason the grant was refused, such as `grant_expired` or `grant_revoked`). A refused elevation is written the same way: an elevation or a request the grant can no longer serve leaves an entry whose `steward_grant` check fails with the reason, and a `security.steward.elevation.refused` event. If the entry can't be written, the request fails with `503 AUDIT_UNAVAILABLE` and nothing is returned. These entries are chained: each one carries a digest of the entry before it, so a deleted or edited entry shows. `sharing.audit.retention` doesn't touch their object ids; `steward.audit_retention` does, and by default it keeps them for good. `GET /api/v1/share/audit` lists them with their `steward_grant_id`, route and counts, but shows their object ids only to the owner and to holders of `approve:steward`. `dpkms audit verify` walks the chain and fails with the first position that does not hold (a gap, an edited entry, a list that no longer matches its digest). It cannot see entries cut from the tail of the chain: the head lives in the same database, so that truncation stays undetected until the signed export manifest records the head outside it.

## Audit who changed what

Every change to who can see what is written to the audit log, whoever makes it: audiences created, members added and removed, policies created and edited, grants made and revoked, ceilings set, key bindings and invites. Each entry names the principal that made the change and what it changed. An invite's link is not stored. Redeeming an invite that names an audience adds the new person to it: that is a `share.member.added` entry too, made by the principal that minted the invite, naming the new person and `via: invite`.

Read the entries as the owner with `ctxt audit list --event-type share.grant.created`. The event types are `share.audience.created`, `share.member.added`, `share.member.removed`, `share.policy.created`, `share.policy.updated`, `share.grant.created`, `share.grant.revoked`, `share.ceiling.set`, `share.key_policy.bound` and `share.invite.minted`. Only the owner reads the audit log.

A change that waits for approval is on the record first as `approval.request.filed`, written by the requester. Once it is approved, the usual `share.*` event follows under the requester's name, with `request_id` and `approvers` in its payload. Nothing else is written while it waits.

`admin:shares` manages who sees what. Its holder cannot widen anyone's view alone: a change that widens it waits for an approver. Changes that narrow access still apply at once, so review these entries when you give `admin:shares` to anyone but yourself.

## Changes by an admin who is not the owner

The owner's changes apply at once. Another admin, a principal holding `admin:shares`, can still make every change that only narrows what people see or alters no one's view, and those apply at once too: creating an audience or a policy, installing a template, removing a member, revoking a grant, shortening a membership, raising a ceiling, binding a key to a policy, editing a policy no grant uses and no key is bound to, and narrowing one a grant or a bound key does use.

A change that could widen what someone sees waits for an approver. That means a new membership or a longer one, a grant, an edit that shows more of a policy already in use (granted, or bound to a key), lowering a ceiling, and unbinding or loosening a key's policy. The server answers `202 Accepted` with the approval request and `Location: /api/v1/approvals/{id}`, and changes nothing. When the server cannot tell whether a change widens (a policy it cannot parse, a filter it cannot compare), it counts as widening.

An approver is the owner, or a principal holding `approve:shares` (the `share-approver` role). Only the owner assigns that role, and no admin role includes it. The requester never approves its own change, and neither does anyone the change benefits: the member being added, the principal whose ceiling is lowered, and every member of the audience a grant reaches, the principal of a key bound to the policy being edited, as they stand when the approver decides. `approvals.share.required` sets how many approvers a request needs (1 by default). The number is fixed when the request is filed, so lowering it never weakens a request that is already pending.

Approving applies the change in one step with the decision. The audit log shows it as the requester's change, with the request id and the approvers. If something the request was filed against has changed in the meantime (the policy was edited, the membership moved, the ceiling changed), the request ends `stale`, nothing is applied, and the requester files it again. A request nobody decides expires after `approvals.pending_ttl` (72 hours by default).

```bash
ctxt share grant partners partners-network     # as an admin who is not the owner
# apr_01J...
# Waiting for approval: apr_01J... (share.grant.create), expires 2026-10-19 09:00.
ctxt approval show apr_01J...                  # as an approver: the frozen change and its digest
ctxt approval approve apr_01J...
```

`ctxt share audience add`, `ctxt share grant`, `ctxt share ceiling` and `ctxt share policy edit` print the request id and exit 0 when a change waits; with `--format json` they print `{"pending": true, "request": ...}`. The Sharing page does not list pending requests yet: use `ctxt approval list --state requested`.

## The backstop

Before an answer leaves the instance, a last check walks the known id paths of the route's declared response shape and searches the body for the values the render layer withheld. Anything the request did not release is stripped, logged as `security.visibility_backstop` and counted. With `dpkms serve --strict-sharing` the request answers 500 instead. This is how every test instance runs: a hit is a bug in the scoped reads or the render layer, never normal operation. The check runs only for shared viewers; the owner pays nothing.

## What a viewer can search

Shared contacts are rendered from their visible fields, so a colleague's card reads `Sarah Lee | Head of Ops @ Acme` and carries no email, phone or note. Two limits apply in this version:

- A partner sees the email on the card but cannot search by it: the contact's `email` field is outside the searchable minimum. An email, phone number or IP address written in visible text is a search term only for a viewer whose policies do not mask its category. A colleague searching a full email address, or a part of one, finds nothing; a partner searching an email written in a note finds the note. This holds for full-text search, `similar==` in RSQL and MCP search. A colleague cannot match on any field their policy leaves out.
- Hiding a field inside the searchable minimum does not hide its terms from search. Each structured type declares the fields that go into the shared search index; for contacts those are `title`, `org`, `role`, `tags` and `city`. A policy that projects out `org` still lets a viewer match on a company name, though the card will not show it. A field that must not even match goes behind a class, with `exclude_classes`, not behind projection.

## Current runtime

This version ships the whole contact slice: audiences, policies, grants, ceilings, key bindings, invites, the Sharing page and the banner; the per-viewer read path that filters objects, edges, entities and search by grants; the render layer that rebuilds a contact from its visible fields and drops derived fields (a contact's summary derives from the whole card, so a viewer never sees one); the backstop; `ctxt share preview` and `ctxt share audit`; masking of emails, phone numbers and IP addresses in visible text and in the shared search index (the `redact` block).

On upgrade, the database migration rewrites the shared search index of existing objects, so their masked values stop matching as soon as the new version starts; the background re-projection that follows (`ctxt upgrade status` shows it) only stamps them. The same migration deletes the vectors of every object whose text holds an email, phone number or IP address, because they were embedded with the values in them. Those objects drop out of vector search, for you as well, until `ctxt embeddings migrate --to <model_id>` embeds them again; it embeds only what is missing.

A viewer whose policy masks something finds an object by vector search only through its masked vector, or through its single vector when its text holds no email, phone number or IP address and nothing is withheld from it. An object whose text holds such a value and that has no masked vector (embedded before you started sharing, embedded again by `ctxt embeddings migrate`, or whose masked embedding failed) is left out of their vector and hybrid ranking; they still find it by full-text search on its other words. Re-analysing the object while the instance shares writes its masked vector.

## Output validation checklist

- `ctxt share audience list` names every invited person under the audience you expected, with the expiry you gave.
- `ctxt share policy list` shows the version you expect after each edit.
- `ctxt share audience list --format json` shows one active grant per audience and policy.
- A shared viewer's `GET /api/v1/whoami` carries `shared.policies` naming the policies you granted.
- `ctxt share preview --as <policy> show <object-id>` renders the card without the fields the policy leaves out.
- `ctxt share audit --principal <id>` lists one entry per request the viewer made, with the objects it carried.

## Troubleshooting

### `no such audience`

The name or id does not exist on the instance. `ctxt share audience list` shows what does; names are lowercase slugs.

### The document is refused

The error names the field: `data:` for the filter, `fields:` for a type's list, `capabilities.search:` for a mode. `mention` and `related` are never accepted in a policy. A `version:` key in the document is ignored; the instance owns it.

### `policy already exists`

A template or a document with a name already stored. Edit the existing policy, or create your own under another name from `ctxt share policy show`.

### 403 `INSUFFICIENT_SCOPE`

The key or session lacks `admin:shares`. Only the `admin` role holds it, and only an admin's browser session does. A person's own key binding goes through `/self/keys/{key}/policy` under `write:self` instead.

## Story alignment

This covers the contact-sharing slice of ADR-080: audiences, share policies and grants (§1, §2), the per-principal ceiling and the owner's preview (§2), the render layer (§5), the backstop (§8), the read audit (§9), invites into audiences and the management surface (§11).
