---
status: paper
---

# US-0423: Record a Stance on Captures and See It Again on Revisit

**System Types:** ctxt, dpkms (self-hosted)
**Personas:** [Knowledge Workers](../../personas/knowledge-workers.md), [Researchers & OSINT Analysts](../../personas/researchers-osint.md)

---

## User Goal

As a knowledge worker or researcher, I want to say where I stand on what I capture (agree, lean agree, neutral, lean disagree, disagree), see my highlights painted back in that color when I return to the page, and change my stance in place, so that my knowledge base records what I think of a source, not only what it says.

---

## Context

A capture today stores content and metadata, but not the reader's position on it. Two highlights from the same article can mean "this is right" and "this is wrong"; without a stance they look the same in search and on revisit. Researchers comparing sources need to see, per claim or per mention, how many of their captures agree or disagree.

A stance is one of five typed values: `agree`, `lean-agree`, `neutral`, `lean-disagree`, `disagree`. It is optional on every capture kind (page, selection, element, list item, note). The browser extension shows the values as green, teal, blue, purple and red; the colors are presentation only and are never stored. A highlight defaults to `neutral`; other kinds carry no stance unless the user picks one. Whether a stance is about the claim or about its usefulness is not a field: the note beside it says which.

On revisit, the extension fetches the page's highlight captures and repaints them by text-quote anchor in their stance color. Hovering a painted highlight shows the stance, the note, the date and the previous stance, and lets the user change it in place; the server keeps the history.

A stance is the owner's opinion data. It is never shown to anyone else: a viewer of a shared object (ADR-080) sees no stance, no stance history and no stance counts built from it, and cannot find it through search filters. The note is owner-only too in v1 (owner decision, 2026-12-13): a note can explain a private stance, so a viewer of a shared object never receives it. A note written by a restricted principal is readable by the server owner, not by people the owner shares with, and the writer does not get it back. The capture form says "notes are private to you" next to the note when the credential is the owner's, and "the server owner can read your notes; people they share with cannot. you won't see it again" otherwise. Including notes in a share is a possible later feature; v1 has no share-policy field for notes.

The browser extension at `extensions/browser/` is the first client. The server field, history and filters are shared, so the CLI, the Raycast extension and the PWA share target use the same value set; those clients are listed below as remaining work.

The extension ships for Chrome and Firefox from one codebase. "The sidebar" in this story is the side panel (Chrome) / sidebar (Firefox); in-page UI is the same on both. Browser builds, install and the Firefox smoke checklist are in [US-0207](./US-0207-web-tab-capture.md).

---

## Delivery Status

Paper. No stance field exists on objects yet, and the extension has no stance picker, repaint or hover card.

---

## Acceptance Criteria

### Browser extension

- [ ] Every capture kind (page, selection, element, list item, note) offers a five-swatch stance picker: full size on the in-page selection card, compact in the sidebar capture form, and in the capture-mode toolbar
- [ ] The stance is sent as the typed value (`agree`, `lean-agree`, `neutral`, `lean-disagree`, `disagree`); no color is sent or stored
- [ ] Keys 1–5 select a stance while the picker is open (`unit-only`)
- [ ] Every swatch carries a label or icon besides its color and meets contrast on light and dark pages (`manual-only`)
- [ ] A highlight defaults to `neutral`; page, element, list item and note captures carry no stance unless one is picked; both defaults are set in options and a change applies to the next capture
- [ ] Wherever a stance is shown, the capture's note is shown beside it
- [ ] The capture form describes the note field with "notes are private to you" when the credential is the owner's, and with "the server owner can read your notes; people they share with cannot. you won't see it again" for any other credential or while it is not known
- [ ] Re-capturing the same passage with a new stance updates the existing capture (same source key); no duplicate object is created
- [ ] On revisit of an allowed domain with lookups on, every highlight whose text-quote anchor resolves is repainted in its stance color
- [ ] A highlight whose anchor no longer resolves (edited page) is listed in the sidebar as "not on page anymore" and is never painted elsewhere
- [ ] Hovering a painted highlight shows a card with stance, note, date and previous stance ("was lean-agree on Nov 3"), and five swatches; picking one changes the color immediately and the history keeps the previous value
- [ ] The selection card, capture-mode toolbar, hover card and preview outline live in closed shadow roots; stance and note never appear in page-readable attributes, class names or text
- [ ] Highlights are painted under neutral highlight names that do not encode the stance
- [ ] With lookups off, or on a domain that is not allowed, nothing is repainted and no request is sent; against a remote server lookups are off by default
- [ ] The sidebar's "this page" section lists every capture from the page with its stance bar and note, filterable by stance with a count per value; the counts cover only the user's own captures from the page and match them; a capture owned by someone else shows a gray bar and counts toward no stance value
- [ ] For a mention on the page, the sidebar shows the user's own stance spread across every source carrying it ("15 captures · 8 for, 3 against") and links to the matching search; the totals match `stance=in=(…)` search counts for the mention

### Browsers

- [ ] Every extension line above runs from the same app code on Chrome and Firefox. Chrome E2E covers them; on Firefox they are covered by the build, manifest and smoke checks of [US-0207](./US-0207-web-tab-capture.md), and the lines that open or show the sidebar depend on the Exo panel primitive (`manual-only`)

### Server

- [ ] Objects carry a nullable stance field limited to the five values; capture bodies and `POST /api/v1/inbox` accept it; any other value is rejected with 400
- [ ] `PATCH` on an object changes its stance and keeps the history (previous value and time); objects carry a `version`, and a `PATCH` with a stale `If-Match` returns 412
- [ ] RSQL `stance==<value>` and `stance=in=(<values>)` filter search results on the caller's own objects only; for an object owned by someone else the stance counts as absent, so the filters match it for no stance value and reveal nothing about the owner's stance
- [ ] Facet counts and sorting by stance use only the caller's own objects, so neither reveals another owner's stance
- [ ] A page-captures lookup returns the highlight captures for a normalized URL with their text-quote anchors (`exact`, `prefix`, `suffix`); notes, stance and stance history are returned only on the caller's own captures
- [ ] Stance spread for a mention returns counts by stance over the caller's own captures carrying that mention; objects owned by others contribute nothing
- [ ] A restricted or shared viewer of an object owned by someone else gets no stance and no stance history on any read: object, search, page-captures lookup, related and seen-before
- [ ] A restricted or shared viewer of an object owned by someone else gets no note on any read that returns the object; the page-captures lookup gives it no `note` key

### Other clients (remaining)

- [ ] CLI capture accepts a stance with the same five values and refuses any other value
- [ ] The Raycast capture command offers the same five stances and sends the typed value
- [ ] The PWA share target sends a stance with the inbox body using the same five values

---

## Implementation Notes

### Values

| Value | Extension color | Meaning |
|-------|-----------------|---------|
| `agree` | green `#2E9E5B` | for |
| `lean-agree` | teal `#1E9AA0` | leaning for |
| `neutral` | blue `#3B6FD8` | no position (highlight default) |
| `lean-disagree` | purple `#7E52C8` | leaning against |
| `disagree` | red `#D64545` | against |

Colors are a presentation choice of the extension; only the value is stored.

### Anchors

A selection capture carries a text-quote anchor: `exact` (the selected text), plus `prefix` and `suffix` of up to 32 characters each. Repaint resolves the anchor against the live page; it never guesses a nearby match.

### Privacy

Repaint fetches run only for allowed domains with lookups on, and lookups are off by default against a remote server. The page-captures lookup sends the URL only, with the fragment and tracking keys stripped; a URL with credential-shaped query keys (ADR-081 `credential_query_key` plus `sig`, `password`, `auth` and signed-URL params such as `X-Amz-*`) is never looked up, so nothing is repainted there. It also sends `history=false`. Lookups to a server start only after a nonce probe confirms `X-Search-History: off`, and a lookup response without that header turns lookups off for the server, so nothing is repainted there (see [US-0424](./US-0424-capture-assist.md)). No cookies are ever sent.

Stance and its history are owner-private (ADR-080): the server returns them only to the owner, and stance filters and stance spread count only the caller's own objects. The history is stored with the object and deleted with it. The note is owner-only in v1 as well: the server's render layer never copies it into a shared or restricted viewer's view, the page-captures lookup reads it for the owner only, and the capture form tells the owner "notes are private to you" and anyone else that the server owner can read their notes.

---

## Open Questions

- Stance on the claim versus on its usefulness is not a field; the note carries it. Revisit if search needs to tell them apart.
- Repaint needs the `tabs` permission, granted at runtime when the user enables lookups; until then nothing is repainted.

---

## Related Stories

- [US-0207: Browser Tab and Element Capture](./US-0207-web-tab-capture.md) -- the capture kinds that carry a stance
- [US-0424: Capture Assist in the Browser](./US-0424-capture-assist.md) -- related objects show each object's stance bar
- [US-0425: Capture List and Grid Items, One Page or Across Pages](./US-0425-list-item-capture.md) -- list items carry a stance like any capture
- [US-0426: Browse the Knowledge Base from the Browser Extension](../search/US-0426-extension-knowledge-dashboard.md) -- stance edit in object detail
- [US-0001: Text Capture with Minimal Friction](../ingestion/US-0001-text-capture-minimal-friction.md) -- inbox capture that also accepts a stance
- [US-0407: Source-Scoped Metadata Facet Search](../search/US-0407-metadata-facet-search.md) -- facet counts behind the stance spread

---

## Personas

- [Knowledge Workers](../../personas/knowledge-workers.md)
- [Researchers & OSINT Analysts](../../personas/researchers-osint.md)

---

## E2E Tests

### E2E (TypeScript)

- planned: `extensions/browser/e2e/stance.spec.ts::stancePickerOnEveryCaptureKind`
- planned: `extensions/browser/e2e/stance.spec.ts::stanceSentAsTypedValue`
- planned: `extensions/browser/e2e/stance.spec.ts::stanceDefaultsFromOptions`
- planned: `extensions/browser/e2e/stance.spec.ts::noteShownBesideStance`
- planned: `extensions/browser/e2e/stance.spec.ts::formSaysNoteIsPrivate`
- planned: `extensions/browser/e2e/stance.spec.ts::recaptureWithNewStanceUpdatesExisting`
- planned: `extensions/browser/e2e/stance.spec.ts::revisitRepaintsHighlightsInStanceColor`
- planned: `extensions/browser/e2e/stance.spec.ts::missingAnchorListedNotPainted`
- planned: `extensions/browser/e2e/stance.spec.ts::hoverChangesStanceAndKeepsHistory`
- planned: `extensions/browser/e2e/stance.spec.ts::lookupsOffNoRepaintNoRequest`
- planned: `extensions/browser/e2e/stance.spec.ts::inPageUiInClosedShadowNoStanceInDom`
- planned: `extensions/browser/e2e/stance.spec.ts::thisPageStanceFilterCountsOwnOnly`
- planned: `extensions/browser/e2e/stance.spec.ts::stanceSpreadMatchesSearchCounts`
- planned: `extensions/raycast/src/commands/capture.test.tsx::sendsTypedStance`

### E2E (Go)

- planned: `test/integration/us0423_stance_highlights_test.go::TestUS0423_StanceFieldAcceptsOnlyFiveValues`
- planned: `test/integration/us0423_stance_highlights_test.go::TestUS0423_PatchKeepsHistoryAndHonoursIfMatch`
- planned: `test/integration/us0423_stance_highlights_test.go::TestUS0423_RSQLStanceFilters`
- planned: `test/integration/us0423_stance_highlights_test.go::TestUS0423_RSQLStanceFiltersRevealNothingToViewer`
- planned: `test/integration/us0423_stance_highlights_test.go::TestUS0423_StanceFacetAndSortOwnOnly`
- planned: `test/integration/us0423_stance_highlights_test.go::TestUS0423_PageCapturesLookupReturnsAnchors`
- planned: `test/integration/us0423_stance_highlights_test.go::TestUS0423_PageCapturesLookupOnlyOwnStance`
- planned: `test/integration/us0423_stance_highlights_test.go::TestUS0423_StanceSpreadPerMention`
- planned: `test/integration/us0423_stance_highlights_test.go::TestUS0423_StanceSpreadIgnoresOthersObjects`
- planned: `test/integration/us0423_stance_highlights_test.go::TestUS0423_StanceHiddenFromSharedViewer`
- planned: `test/integration/us0423_stance_highlights_test.go::TestUS0423_NoteHiddenFromSharedViewer`
- planned: `test/integration/us0423_stance_highlights_test.go::TestUS0423_CLICaptureAcceptsStance`
- planned: `test/integration/us0423_stance_highlights_test.go::TestUS0423_ShareTargetInboxAcceptsStance`
