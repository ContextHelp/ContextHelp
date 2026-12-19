---
status: paper
---

# US-0424: Capture Assist in the Browser

**System Types:** ctxt, dpkms (self-hosted)
**Personas:** [Knowledge Workers](../../personas/knowledge-workers.md), [Researchers & OSINT Analysts](../../personas/researchers-osint.md)

---

## User Goal

As a knowledge worker or researcher, I want the capture form to suggest labels, complete the tags and mentions I type, show what my knowledge base already holds about the page, let me stage several captures from one page before sending them, show me what will be ingested, and let me switch the target profile in one action, so that I label at capture time without leaving the page and without creating duplicates or noise.

---

## Context

Labeling after the fact rarely happens; labeling at capture time works only when it costs a click. Capture assist covers six parts, all on every capture kind (page, selection, element, list item, note):

- **(a) Suggest.** When a capture form opens, the server proposes tags and mentions from the redacted draft content, URL and title. Existing tags and entities come first; a new value is marked new. Suggestions never block a capture. Two backends can touch draft content, and the server reports the kind of each (`none`, `local` or `hosted`): `model` for the suggest model and `embedding` for the embedder behind related and seen-before. When either is `hosted`, the extension sends draft content to the calls that use it only after the user opts in for that server; until then suggest is match-only. Match-only suggest still sends the URL and title to that server, which matches them against existing tags and entities without calling a model. Like every request sent before submit (see Privacy), suggest is off against a server that is not on loopback until the user turns lookups on.
- **(b) Autocomplete.** Typing `#` or `@` in the note or hints field completes over existing tags or entities, with usage counts and case variants merged, and a last row to create a new value.
- **(c) Related and seen-before.** Up to five related objects (same source, then shared mentions, then similar content); in the browser extension they show only inside the open Captured before banner, as designed, with no related list under the form. When the page is already known, the form offers to add the new capture to the existing object instead of creating another. Similar content uses the server's embedder; when its `embedding` kind is `hosted` and the user has not opted in, related and seen-before get no draft content and show same-source and shared-mention rows only.
- **(d) Capture more (pending captures).** After the first gesture on a page, capture mode stays on: each further gesture (highlight, element, items, note, whole page) stages a pending capture. No pending capture is sent to the server until the user presses "Capture N"; one or all can be removed before.
- **(e) Ingest preview.** Before submit, the page shows what the pipeline would ingest: the kept region outlined, dropped blocks dimmed with "include anyway". The outline comes from the same client extraction that builds the payload, so the outline is what is sent. On repository hosts (GitHub, GitLab, Bitbucket) the extension sends no page content: the server fetches the repository, and a server dry run on the URL alone gives the label.
- **(f) Profile switch.** The sidebar header shows the active profile on every screen; switching retargets pending and new captures and refetches what the sidebar shows.

Suggestions and related objects are computed on the server, so every client gets the same results. The browser extension at `extensions/browser/` is the first client; the CLI and the Raycast extension are listed below as remaining work.

The extension ships for Chrome and Firefox from one codebase. "The sidebar" in this story is the side panel (Chrome) / sidebar (Firefox); in-page UI is the same on both. Browser builds, install and the Firefox smoke checklist are in [US-0207](./US-0207-web-tab-capture.md).

---

## Delivery Status

Paper. The extension popup prototype completes `#` tags and `@` mentions over existing tags and entities, and validates a mention when its token is committed; it has no usage counts, case merging or "create as new" row, and the sidebar that replaces the popup is not built. `POST /suggest/tags` and `POST /suggest/mentions` are documented in [api-rest.md](../../api/api-rest.md) but not built. Related-for-a-draft, attach, sitting, pending captures, ingest preview and the dry-run endpoint are not built.

---

## Acceptance Criteria

### (a) Suggest

- [ ] When a capture form opens, suggested tags and mentions render as dashed chips within 1.5 s on localhost; existing tags and entities come first; a new value carries a `NEW` badge
- [ ] The user can capture before suggestions arrive; with the server unreachable or no provider configured, no chips render, no error state is shown, and the capture is unaffected
- [ ] Accepted chips land on the object as tags or mentions, dismissed chips do not, and the accept and dismiss decisions are sent with the capture
- [ ] The suggestion request is a `POST` with redacted draft content, URL and title in a JSON body; none of them appears in the request URL
- [ ] A secret in the page is absent from the suggestion request, also when redaction is turned off for captures
- [ ] The server does not persist or log suggestion input unless it is captured
- [ ] Every suggest response (`GET` prefix lookup and `POST`) reports two kinds, each `none`, `local` or `hosted`: `model` (the suggest model) and `embedding` (the embedder for related and seen-before); related and seen-before responses report `embedding`
- [ ] When `model` is `hosted`, no draft content is sent to suggest until the user opts in for that server; until then suggest is match-only (URL, title and typed prefixes matched against existing tags and entities) and the form says why
- [ ] When `embedding` is `hosted`, no draft content is sent to related or seen-before until the user opts in for that server; until then they show same-source and shared-mention rows only and the form says why
- [ ] Per server, per local calendar day, at most 300 suggest, related and seen-before requests send draft content to a kind the server reports as `hosted` (options can lower, not raise); past that, suggest stays match-only and related and seen-before skip the embedding, and the form says why
- [ ] Match-only suggest is a `POST` with URL and title and no draft content; the server matches them against existing tags and entities and calls no model, whatever the model kind
- [ ] The opt-in names the server and says which kind is hosted (`model`, `embedding` or both) and that draft content reaches it; it applies to that server only, and changing the server URL or either kind changing to `hosted` asks again

### (b) Autocomplete

- [ ] Typing `#` or `@` in the note or hints field opens a dropdown over existing tags or entities: case-insensitive prefix match, usage count per entry, last row "Create `<value>` as new"
- [ ] Case variants are merged (`Go` and `go` appear once, with one combined count) in tag counts and prefix search
- [ ] The dropdown is keyboard driven (arrows move, Enter or Tab accepts, Esc closes) and appears within 150 ms after a 150 ms debounce on localhost
- [ ] An uncommitted unknown value is never sent; a committed new value is marked new; a mention is validated when its token is committed
- [ ] The prefix lookup sends `q` of at most 64 characters; a longer token is not sent and the dropdown shows no server matches for it

### (c) Related and seen-before

- [ ] Up to five related objects ordered same source, then shared mentions, then similar content (in the browser extension inside the open Captured before banner only, no list under the form); each row shows title, type, date, reason and the object's stance bar; results respect the active profile and the viewer's visibility; the stance bar shows only the viewer's own stance and is gray on objects the viewer does not own
- [ ] On a known URL the form shows "You captured this page on `<date>` · `<n>` captures" with the correct date and count, and offers **Add to it** and **New capture**
- [ ] **Add to it** links the capture to the existing object; no new page object is created
- [ ] Opening a related object (from Captured before's Details) in the sidebar and coming back keeps the capture form content
- [ ] With `embedding` `hosted` and no opt-in for that server, the related and seen-before requests carry no draft content and the rows come from same source and shared mentions only

### (d) Capture more (pending captures)

- [ ] After the first capture gesture on a page, capture mode stays on until Done or Esc, with a floating toolbar (highlight, pick element, pick items, note, whole page, active stance), the picker armed and highlight-on-release active
- [ ] Each gesture stages a pending capture and sends nothing: three gestures leave three pending captures and zero requests to the server
- [ ] × on a pending capture removes it and its highlight or outline on the page; "Discard all" leaves zero pending captures and no highlights
- [ ] Carry-over chips (hints, mentions) apply to every pending capture; the footer shows the target profile and "Capture N"
- [ ] "Capture N" submits every pending capture as its own capture body in one batch sharing one sitting id; each becomes its own object linked to the page object
- [ ] Pending captures survive closing the sidebar and worker eviction; after the tab navigates away they are kept 24 h and offered on return
- [ ] A submitted capture that cannot be delivered (server unreachable or 5xx) is retried with exponential backoff, each delay capped at 1 h, for at most 8 attempts; retries survive worker eviction (`unit-only` for the delay schedule)
- [ ] After the 8th failed attempt the capture stays in the outbox marked failed and is not retried again; the user can retry it (a new round of at most 8 attempts, same idempotency key) or discard it
- [ ] A retried capture that already reached the server is not ingested a second time (same idempotency key)
- [ ] Esc exits capture mode and disarms the picker without discarding pending captures

### (e) Ingest preview

- [ ] On an article, the kept region is outlined with "Will be ingested · `<pipeline>` · `<strategy>` · ~`<words>` words", and the outline text equals the posted markdown, modulo formatting
- [ ] Dropped blocks (navigation, aside, related, ads, signup) are dimmed with "Skipped: … · include anyway"; "include anyway" adds that block's text to the posted body
- [ ] For list items, each item's ingested fields (title, authors, abstract, link, date) are outlined and the rest is marked skipped
- [ ] On a repository host URL, the label comes from a server dry run on the URL alone and the page is not outlined; the dry run creates no object and no job
- [ ] A capture on a repository host (GitHub, GitLab, Bitbucket) sends the URL and title with no page content; the server fetches the repository
- [ ] No capture and no pending item is sent before submit; the preview itself sends no page content

### Requests before submit

- [ ] Before "Capture N" the extension sends only these requests: suggest, related and seen-before for an open draft (redacted draft content, URL, title); the autocomplete prefix lookup (the typed `#` or `@` token as `q`, at most 64 characters); the search-history probe (a random nonce); URL lookups for the badge and "this page" and the page-captures lookup for repaint (URL only); the ingest dry run for pipelines that fetch on the server (URL only). Any other request before submit fails the test
- [ ] Every request sent before submit is redacted, also when redaction is turned off for captures in options
- [ ] All of them obey the domain allow and deny list in options; deny wins
- [ ] Against a server that is not on loopback, none of them is sent until the user turns lookups on in options
- [ ] dpkms does not persist or log the draft content in suggest, related and seen-before request bodies
- [ ] Before the first URL lookup to a server, and after any change of server, the extension sends one `GET /api/v1/search` for a random nonce with `history=false`; URL lookups for that server start only if the response carries `X-Search-History: off`, so a server that ignores `history=false` records only the nonce, never a URL
- [ ] URL lookups and page-captures lookups send `history=false`; when the probe or a lookup response does not carry `X-Search-History: off`, the extension turns lookups off for that server and options and the sidebar say why (the server would keep visited URLs in search history)
- [ ] Before any lookup the URL is canonicalised: fragment dropped, tracking keys stripped; a URL with credential-shaped query keys (ADR-081 `credential_query_key` plus `sig`, `password`, `auth` and signed-URL params such as `X-Amz-*`) is not looked up at all, and no lookup request carries such a key or value

### (f) Profile switch

- [ ] The sidebar header on every screen shows the active profile (initial and name) and a health dot; a click or `Cmd+Shift+P` opens the profile list, keys 1–9 pick, Esc closes
- [ ] Switching sets the target of pending and new captures (the footer shows the new target) and refetches related objects, this page, search and the badge count scoped to the new profile
- [ ] The choice persists as the session's active profile across sidebar reopen; the default profile in options changes only when "make default" is chosen

### Browsers

- [ ] Every extension line above runs from the same app code on Chrome and Firefox. Chrome E2E covers them; on Firefox they are covered by the build, manifest and smoke checks of [US-0207](./US-0207-web-tab-capture.md), and the lines that open or show the sidebar depend on the Exo panel primitive (`manual-only`)

### Server

- [ ] `POST /suggest/tags` and `POST /suggest/mentions` take content, URL and title in a JSON body and return ranked values with existing first, a `new` flag and the model kind; a `GET` with content in the query string is not accepted
- [ ] The autocomplete prefix lookup (`GET` with `q`) takes only the token typed after `#` or `@`, never draft content, and reports the model kind
- [ ] Suggest accepts only the owner's key; any other principal is refused
- [ ] The server redacts suggest input before any model sees it, also when the client already redacted it
- [ ] A hosted model computes suggestions only when the operator turned it on with an explicit flag; an unset or automatic backend never selects a hosted model, and `model` is then `none` or `local`
- [ ] A hosted embedder runs on draft content for related and seen-before only behind the same operator flag; without it, related and seen-before for a draft use same source and shared mentions only, and `embedding` is then `none` or `local`
- [ ] Suggest responses (`GET` and `POST`) carry `model` and `embedding`; related and seen-before responses carry `embedding`; each reflects the backend that the call would use on draft content
- [ ] A suggest request without draft content is answered by matching existing tags and entities only; no model is called
- [ ] Accept and dismiss feedback is recorded only from `suggestions_feedback` on a submitted capture body; the suggest endpoints record nothing
- [ ] Related and seen-before for a draft are `POST` with the draft in a JSON body, never a `GET` with content in the query string
- [ ] Suggest, related and seen-before input is neither stored nor written to server logs (access log included) unless it is captured
- [ ] `GET /api/v1/search` and the page-captures lookup with `history=false` write no search history and answer with `X-Search-History: off`
- [ ] Related for a draft returns same-source, shared-mention and similar-content objects, scoped to profile and visibility, each with a reason; the stance is returned only on objects the caller owns
- [ ] A restricted or shared viewer gets no stance and no stance history on related or seen-before rows for objects owned by someone else
- [ ] `attach_to` on a capture body links the capture to an existing object; every capture from a page is linked to its page object; the sitting id is stored
- [ ] `POST /api/v1/capture/preview` with a URL (and optional pipeline) returns pipeline, strategy, what the server would fetch and keep, and a word estimate, without creating an object or a job; any fetch it makes goes through the same outbound guard as the URL pipelines

### Other clients (remaining)

- [ ] CLI capture shows suggested tags and mentions and related objects for a draft from the same server endpoints before it submits
- [ ] The Raycast capture form shows the same suggestions and related objects, with autocomplete over existing tags and entities

---

## Implementation Notes

### Capture states

A capture moves `pending → queued → sent → done | failed`, plus `rejected` (4xx) and `unauthorized` (401, retries stop). `pending` is staged in the browser and never sent; pending captures are stored in IndexedDB. A `queued` capture that the server does not accept (unreachable or 5xx) is retried with exponential backoff, each delay capped at 1 h, for at most 8 attempts; then it stays in the outbox as `failed` until the user retries or discards it. The idempotency key stays the same across retries, so the server ingests it once.

### Capture body additions

| Field | Purpose |
|-------|---------|
| `suggestions_feedback` | accepted and dismissed suggestions; the only place feedback is recorded |
| `attach_to` | object id to add the capture to (seen-before "Add to it"); never a list object (`400`) |
| `sitting_id` | one per page visit; shared by a "Capture N" batch |
| `include[]` | selectors of blocks added with "include anyway" |

### Privacy

No capture and no pending item leaves the browser before "Capture N". Before that, the extension sends only:

- suggest, related and seen-before for an open draft: redacted draft content, URL and title, as a `POST` with a JSON body;
- the autocomplete prefix lookup: the typed `#` or `@` token as `q`, at most 64 characters (a longer token is not sent), nothing else from the draft;
- the search-history probe: one search for a random nonce, before the first URL lookup to a server and after any server change;
- URL lookups (badge, "this page") and the page-captures lookup for repaint: URL only;
- the ingest dry run for pipelines that fetch on the server: URL only.

These requests obey the domain allow and deny list (deny wins) and stay off against a server that is not on loopback until the user turns lookups on. They are always redacted: turning redaction off in options applies to captures only. dpkms does not store or log the draft content sent to suggest, related and seen-before (request bodies). URL lookups use the search route with the URL in the query string, so a server or proxy access log can record visited URLs on allowed domains; that is a recorded risk, limited by the opt-in and the domain list. Lookups send `history=false`, and the server confirms with `X-Search-History: off`; a server that does not confirm would keep visited URLs in search history, so the extension turns lookups off for it and says why. The nonce probe settles this before the first URL leaves the browser: an older server that ignores `history=false` records only the nonce. Lookup URLs are canonicalised first (fragment dropped, tracking keys stripped), and a URL with credential-shaped query keys (ADR-081 `credential_query_key` plus `sig`, `password`, `auth` and signed-URL params such as `X-Amz-*`) is not looked up at all, so magic links, reset links, OAuth codes and signed URLs do not reach access logs. A capture sends its URL as posted: the user chose to keep that page, and the server may need the full URL to fetch it.

Suggest runs only on the owner's key, and the server redacts its input before any model sees it. Two backends can touch draft content: the suggest model and the embedder behind related and seen-before. A hosted one of either is used only when the operator turns it on with one explicit flag. Suggest responses (`GET` and `POST`) report both kinds, `model` and `embedding` (`none`, `local`, `hosted`); related and seen-before responses report `embedding`. The `GET` prefix lookup carries no draft content, so the extension knows both kinds before it sends any. When `model` is `hosted`, draft content goes to suggest only after the user opts in for that server, and until then suggest is match-only; when `embedding` is `hosted`, the same holds for related and seen-before, which fall back to same source and shared mentions. Match-only suggest still sends the URL and title to that server; the server matches them against existing tags and entities and calls no model. Accept and dismiss feedback travels with the submitted capture, never with a suggest request.

### Spend

Extension-initiated model spend is bounded by the spend rule of ADR-092: hosted suggest and hosted draft embeddings are off by default, capture pipelines run on the server's configured providers like any other capture, across-pages collection has page and item caps per walk, and a batch above 50 items asks for confirmation showing the item count and the server's `embedding` kind. Per server, at most 5 across-pages walks and 500 captured items a day; options can lower these limits, never raise them, and above a limit the extension refuses and says why ([US-0425](./US-0425-list-item-capture.md)). Retries are limited to 8 attempts, each backoff delay capped at 1 h, with one idempotency key. dpkms has no server-wide spend cap and none is required (owner decision, 2026-12-12), so v1 has no budget-exhausted error or state. Hosted suggest, related and seen-before calls that send draft content are limited to 300 a day per server; the daily limits count per browser profile, not per tenant.

On repository hosts (GitHub, GitLab, Bitbucket) no page content is sent: the capture and the dry run carry the URL, and the server fetches the repository.

Redaction tags secret-shaped strings (keys, tokens, card numbers); it does not remove personal data. The user can turn it off for captures, which the ingest preview then shows unredacted. The ingest preview sends no content; the server dry run gets the URL only. Every extension request is bearer-only with credentials omitted; no cookies are ever sent.

---

## Open Questions

- Related count (five assumed), and whether "similar content" requires embeddings; without embeddings, related falls back to same source and shared mentions.
- Where suggestions come from when the model kind is `none`: vocabulary and entity match only (assumed), or no suggestions.

---

## Related Stories

- [US-0207: Browser Tab and Element Capture](./US-0207-web-tab-capture.md) -- the capture kinds assisted here
- [US-0423: Record a Stance on Captures and See It Again on Revisit](./US-0423-stance-highlights.md) -- stance on every pending capture and related row
- [US-0425: Capture List and Grid Items, One Page or Across Pages](./US-0425-list-item-capture.md) -- list items staged as pending captures
- [US-0426: Browse the Knowledge Base from the Browser Extension](../search/US-0426-extension-knowledge-dashboard.md) -- the full-tab view reusing these components
- [US-0001: Text Capture with Minimal Friction](../ingestion/US-0001-text-capture-minimal-friction.md) -- profile picker at capture
- [US-0011: Assign Tags From Vocabulary](../enrichment/US-0011-assign-tags-from-vocabulary.md) -- existing vocabulary behind suggestions
- [US-0009: Extract Entities and Mentions](../enrichment/US-0009-extract-entities-and-mentions.md) -- existing entities behind mention suggestions
- [US-0404: Fingerprint Dedup at Ingest](../ingestion/US-0404-fingerprint-dedup.md) -- seen-before avoids duplicate page objects

---

## Personas

- [Knowledge Workers](../../personas/knowledge-workers.md)
- [Researchers & OSINT Analysts](../../personas/researchers-osint.md)

---

## E2E Tests

### E2E (TypeScript)

- planned: `extensions/browser/src/assist/limits.test.ts::hostedPresubmitCallsCappedPerDay`
- planned: `extensions/browser/e2e/assist.spec.ts::suggestedChipsExistingFirstNewBadged`
- planned: `extensions/browser/e2e/assist.spec.ts::captureBeforeSuggestionsAndServerDown`
- planned: `extensions/browser/e2e/assist.spec.ts::acceptedChipsLandDismissedDoNot`
- planned: `extensions/browser/e2e/assist.spec.ts::suggestionRequestIsRedacted`
- planned: `extensions/browser/e2e/assist.spec.ts::suggestionRequestIsPostWithBody`
- planned: `extensions/browser/e2e/assist.spec.ts::autocompleteListsCountsAndCreateRow`
- planned: `extensions/browser/e2e/assist.spec.ts::autocompleteMergesCaseVariants`
- planned: `extensions/browser/e2e/assist.spec.ts::autocompleteKeyboardOnly`
- planned: `extensions/browser/e2e/assist.spec.ts::uncommittedUnknownValueNeverSent`
- planned: `extensions/browser/e2e/assist.spec.ts::prefixOver64CharsNotSent`
- planned: `extensions/browser/e2e/assist.spec.ts::relatedRowsOrderedWithReasonAndOwnStance`
- planned: `extensions/browser/e2e/assist.spec.ts::seenBeforeShowsDateAndCount`
- planned: `extensions/browser/e2e/assist.spec.ts::addToItAttachesNoNewPageObject`
- planned: `extensions/browser/e2e/assist.spec.ts::openingRelatedKeepsForm`
- planned: `extensions/browser/e2e/assist.spec.ts::relatedFallsBackWithoutEmbeddingOptIn`
- planned: `extensions/browser/e2e/pending.spec.ts::captureModeStaysOnUntilDone`
- planned: `extensions/browser/e2e/pending.spec.ts::gesturesStagePendingWithZeroRequests`
- planned: `extensions/browser/e2e/pending.spec.ts::removeOneAndDiscardAll`
- planned: `extensions/browser/e2e/pending.spec.ts::carryChipsApplyToAllPending`
- planned: `extensions/browser/e2e/pending.spec.ts::captureNPostsBatchSharingSitting`
- planned: `extensions/browser/e2e/pending.spec.ts::pendingSurvivesCloseEvictionAndNavigation`
- planned: `extensions/browser/e2e/pending.spec.ts::escExitsWithoutDiscarding`
- planned: `extensions/browser/src/jobs/capture-submit.test.ts::backoffExponentialCappedAtOneHour`
- planned: `extensions/browser/e2e/pending.spec.ts::failedAfterEightAttemptsRetryOrDiscard`
- planned: `extensions/browser/e2e/pending.spec.ts::retryNotIngestedTwice`
- planned: `extensions/browser/e2e/preview.spec.ts::outlineEqualsPostedMarkdown`
- planned: `extensions/browser/e2e/preview.spec.ts::skippedBlocksDimmedIncludeAnyway`
- planned: `extensions/browser/e2e/preview.spec.ts::listItemFieldsOutlined`
- planned: `extensions/browser/e2e/preview.spec.ts::repoHostUsesServerDryRun`
- planned: `extensions/browser/e2e/preview.spec.ts::repoHostCaptureSendsUrlOnly`
- planned: `extensions/browser/e2e/preview.spec.ts::noCaptureOrPendingSentBeforeSubmit`
- planned: `extensions/browser/e2e/presubmit.spec.ts::onlyListedRequestsBeforeSubmit`
- planned: `extensions/browser/e2e/presubmit.spec.ts::presubmitRedactedWithRedactionOff`
- planned: `extensions/browser/e2e/presubmit.spec.ts::denyListBlocksPresubmitRequests`
- planned: `extensions/browser/e2e/presubmit.spec.ts::remoteServerOffUntilOptIn`
- planned: `extensions/browser/e2e/presubmit.spec.ts::historyProbeBeforeFirstLookup`
- planned: `extensions/browser/e2e/presubmit.spec.ts::probeRepeatedAfterServerChange`
- planned: `extensions/browser/e2e/presubmit.spec.ts::lookupsOffWithoutHistoryOffHeader`
- planned: `extensions/browser/e2e/presubmit.spec.ts::credentialUrlsAreNeverLookedUp`
- planned: `extensions/browser/e2e/presubmit.spec.ts::matchOnlySuggestSendsUrlAndTitle`
- planned: `extensions/browser/e2e/presubmit.spec.ts::modelAndEmbeddingKindsReadFromSuggestAndPrefix`
- planned: `extensions/browser/e2e/presubmit.spec.ts::embeddingKindReadFromRelated`
- planned: `extensions/browser/e2e/presubmit.spec.ts::hostedModelNoDraftUntilOptIn`
- planned: `extensions/browser/e2e/presubmit.spec.ts::hostedEmbeddingNoDraftToRelatedUntilOptIn`
- planned: `extensions/browser/e2e/presubmit.spec.ts::hostedOptInPerServerAskedAgain`
- planned: `extensions/browser/e2e/profile.spec.ts::headerSwitcherOpensAndPicks`
- planned: `extensions/browser/e2e/profile.spec.ts::switchRetargetsAndRefetches`
- planned: `extensions/browser/e2e/profile.spec.ts::sessionChoicePersistsDefaultUnchanged`
- planned: `extensions/raycast/src/commands/capture.test.tsx::showsSuggestionsAndRelated`

### E2E (Go)

- planned: `test/integration/us0424_capture_assist_test.go::TestUS0424_SuggestRanksExistingFirstWithModelKinds`
- planned: `test/integration/us0424_capture_assist_test.go::TestUS0424_PrefixLookupTokenOnlyWithModelKinds`
- planned: `test/integration/us0424_capture_assist_test.go::TestUS0424_RelatedReportsEmbeddingKind`
- planned: `test/integration/us0424_capture_assist_test.go::TestUS0424_SuggestOwnerKeyOnly`
- planned: `test/integration/us0424_capture_assist_test.go::TestUS0424_SuggestRedactsBeforeModel`
- planned: `test/integration/us0424_capture_assist_test.go::TestUS0424_HostedModelOnlyWithOperatorFlag`
- planned: `test/integration/us0424_capture_assist_test.go::TestUS0424_HostedEmbedderOnlyWithOperatorFlag`
- planned: `test/integration/us0424_capture_assist_test.go::TestUS0424_SuggestWithoutContentMatchOnly`
- planned: `test/integration/us0424_capture_assist_test.go::TestUS0424_FeedbackOnlyFromCaptureBodies`
- planned: `test/integration/us0424_capture_assist_test.go::TestUS0424_TagCaseVariantsMerged`
- planned: `test/integration/us0424_capture_assist_test.go::TestUS0424_SuggestTakesPostBodyOnly`
- planned: `test/integration/us0424_capture_assist_test.go::TestUS0424_DraftBodiesNotStoredOrLogged`
- planned: `test/integration/us0424_capture_assist_test.go::TestUS0424_LookupHistoryOffConfirmedByHeader`
- planned: `test/integration/us0424_capture_assist_test.go::TestUS0424_RelatedForDraftScopedWithReason`
- planned: `test/integration/us0424_capture_assist_test.go::TestUS0424_RelatedHidesStanceFromNonOwner`
- planned: `test/integration/us0424_capture_assist_test.go::TestUS0424_AttachToLinksExistingObject`
- planned: `test/integration/us0424_capture_assist_test.go::TestUS0424_CapturePreviewCreatesNothing`
- planned: `test/integration/us0424_capture_assist_test.go::TestUS0424_CapturePreviewUsesOutboundGuard`
- planned: `test/integration/us0424_capture_assist_test.go::TestUS0424_CLIShowsSuggestionsAndRelated`
