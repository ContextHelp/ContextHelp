---
status: paper
---

# US-0425: Capture List and Grid Items, One Page or Across Pages

**System Types:** ctxt, dpkms (self-hosted)
**Personas:** [Knowledge Workers](../../personas/knowledge-workers.md), [Researchers & OSINT Analysts](../../personas/researchers-osint.md)

---

## User Goal

As a researcher or knowledge worker looking at a list of results (search results, a paper listing, a product grid), I want to pick one item and have the extension find the others, then capture the ones I choose, every item on the page, or every item across the list's pages, so that each item becomes its own object without clipping them one by one.

---

## Context

Many sources present what matters as a repeated item: a result row, a card in a grid, an entry in a paper listing. Clipping the whole page loses the item boundaries; clipping each item by hand does not scale past a few. A list often spans several pages behind a "Next" link or a "load more" button.

In capture mode, "Pick items" lets the user click one item. The extension walks up from the click to the nearest ancestor whose siblings share its structure, outlines the matching siblings as candidates, and builds a field map (title, link, authors or byline, date, summary) from the first pick that it reuses for the rest. The user then chooses a scope: the items selected, all items on this page, or all items across pages. Each item becomes a pending capture of kind `item` with its own source (the item's link) and a shared reference to the list. Nothing is sent until the user presses "Capture N" (see [US-0424](./US-0424-capture-assist.md) (d)).

"All across pages" walks the list's pagination in the browser: a background tab on the same origin, in the user's own session, with the host access the user already granted. It stops at the last page, at 20 pages, at 200 items, or on cancel, and keeps what it collected. Every item becomes its own ingest run on the server, so these bounds also bound the server work one gesture can start: above 50 items, "Capture N" asks for confirmation, showing the item count and the server's `embedding` kind. Per server, the extension also allows at most 5 across-pages walks and 500 captured items a day; above either limit it refuses and says why. On the server, items are linked to one list object, and collecting the same list again stages only new items.

The extension ships for Chrome and Firefox from one codebase. "The sidebar" in this story is the side panel (Chrome) / sidebar (Firefox); in-page UI is the same on both. Browser builds, install and the Firefox smoke checklist are in [US-0207](./US-0207-web-tab-capture.md).

---

## Delivery Status

Paper. The extension has no item picker, field map, scope bar or pager walk; the server has no `item` capture kind or list object.

---

## Acceptance Criteria

### Pick items and select all on the page

- [ ] On a search-results fixture and on a grid fixture, picking one item outlines every sibling sharing its structure (same tag and class signature, at least three siblings, similar subtree) as a dashed candidate; clicking a candidate toggles it
- [ ] The field map built from the first pick (title, link, authors or byline, date, summary) is applied to every selected item; toggling an outlined field adds or removes it for all items
- [ ] After at least one pick, an in-page bar and the sidebar scope block offer "N selected", "all M on this page" and "all across pages"
- [ ] "All M on this page" stages M pending item captures, each with its fields, its own normalized item link as source, and a shared list reference (list page URL, detected query, pages covered)
- [ ] When the pattern does not fit (irregular markup), the user can still capture the item with element capture (`manual-only`)

### Across pages

- [ ] A pager is detected from `rel=next`, a "Next" or "›" link near the list, numbered page links, or a "load more" button (`unit-only`)
- [ ] On a 13-page fixture site with 12 items per page, "all across pages" stages all 156 items, shows progress in the sidebar (pages done and found, items found) and the stated total when the page gives one, and closes its background tabs when done
- [ ] Cancel at page 5 keeps the items staged from pages 1–5
- [ ] A page that fails (500 on page 7) is listed with a retry, and pages 8–13 are still collected
- [ ] The walk stops after 20 pages and says so; options can set a lower page limit, never a higher one
- [ ] The walk stops at 200 staged items and says so (a 312-item fixture stages 200); options can set a lower item limit, never a higher one
- [ ] A failed page is never retried automatically; each retry is one user click and loads that page once
- [ ] "Capture N" with more than 50 items asks for confirmation, showing the item count and the server's reported `embedding` kind (`none`, `local` or `hosted`), before anything is sent; declining sends nothing and keeps the items staged
- [ ] Per server, at most 5 "all across pages" walks a day: a sixth walk is refused before any background tab opens, and the sidebar says the daily walk limit is reached
- [ ] Per server, at most 500 captures a day (every submitted capture counts, any kind; the day is the local calendar day): a "Capture N" batch that would pass the limit is refused whole before anything is sent, stays staged, and the sidebar says how many captures are left today
- [ ] Options can lower the daily walk and item limits, never raise them
- [ ] Against a fake provider that counts calls, with confirmations accepted: the first walk of a 312-item list stages 200 (the per-walk item limit) and its batch makes 200 calls; a second walk of that list stages the remaining 112 (312 calls); a walk of a second 312-item list stages 200, and that batch is refused whole because it would pass the daily limit (still 312 calls, nothing sent, the sidebar says 188 captures are left today); a "Capture N" of 188 of those items is sent (500 calls); a further "Capture N" that day sends nothing; the fourth and fifth walks run and the sixth is refused; the provider never counts more than 500 calls
- [ ] Pages load one at a time with a delay between page loads; no two pages of a walk load at once
- [ ] A next link to another origin either asks for that origin's host access first or stops; no background tab opens on an origin without access
- [ ] A list that grows by "load more" is driven in place in the current tab
- [ ] No item content is sent to the server before "Capture N" (and its confirmation above 50 items), and no cookies are ever sent

### Browsers

- [ ] Every extension line above runs from the same app code on Chrome and Firefox. Chrome E2E covers them; on Firefox they are covered by the build, manifest and smoke checks of [US-0207](./US-0207-web-tab-capture.md), and the lines that open or show the sidebar depend on the Exo panel primitive (`manual-only`)

### Server

- [ ] A capture body of kind `item` (`content`, `fields{}`, item `source`, `list { url, query?, pages[] }`) creates one object per item, linked by `contains` edges to one list object per list URL and query
- [ ] Collecting the same list again creates no duplicate items (dedupe by item source, else by content hash), and `GET /api/v1/lists/{id}/items?source=` lets the client skip items already captured, so a re-collect stages only new items

### Other clients

No remaining lines: item detection needs the live page and the browser session. List objects and their items are ordinary objects, readable by every client over the existing search and object APIs.

---

## Implementation Notes

### Collection job

The across-pages walk runs as a background job in the extension: open the next page in a background tab, wait for load, apply the item pattern and field map, stage items as pending, follow the next pager. Pages are visited one at a time with a small delay. Failed pages are listed, never retried in a loop: a retry is a user click. The job state (pattern, field map, pager, page and item limits, pages done, items found, failed pages) survives worker eviction.

### Spend bounds

Each submitted item runs the ingest pipeline on the server, with model-backed steps when a provider is configured. One gesture therefore stays bounded: at most 20 pages and 200 items per walk, confirmation above 50 items (with the item count and the server's `embedding` kind) before "Capture N" sends anything, and no automatic retries of failed pages. One day stays bounded too: per server, at most 5 across-pages walks and 500 captured items; a walk or batch that would pass a limit is refused whole, says why and what is left today, and the batch stays staged. Options may lower every limit, never raise it. Submitted items that fail to deliver are retried at most 8 times, each backoff delay capped at 1 h, with one idempotency key each (see [US-0424](./US-0424-capture-assist.md)). These bounds are the spend rule of ADR-092. dpkms has no server-wide spend cap, so v1 has no budget-exhausted error or state; a server-wide cap is not required (owner decision, 2026-12-12); limits count per browser profile, not per tenant.

### Risk

Walking a site's pages in the user's session may break that site's terms of service or trip its rate limits or bot checks. The page and item limits, the delay between pages and the explicit start keep the walk a user action, not a crawler.

### Permissions

Background tabs open on the list's own origin only, reusing that origin's host access. A pager link to another origin asks for that access first, or the walk stops.

---

## Open Questions

- Server-side collection for public lists (dpkms fetches the pages, no browser session) as an alternative to walking tabs in the browser; not planned unless browser walking proves unreliable.

---

## Related Stories

- [US-0424: Capture Assist in the Browser](./US-0424-capture-assist.md) -- pending captures, "Capture N" and the ingest preview of item fields
- [US-0423: Record a Stance on Captures and See It Again on Revisit](./US-0423-stance-highlights.md) -- a stance on item captures
- [US-0207: Browser Tab and Element Capture](./US-0207-web-tab-capture.md) -- element capture, the fallback for irregular lists
- [US-0203: arXiv Paper Capture and Indexing](./US-0203-arxiv-capture.md) -- paper listings, a common list source
- [US-0404: Fingerprint Dedup at Ingest](../ingestion/US-0404-fingerprint-dedup.md) -- content-hash dedupe on re-collect

---

## Personas

- [Knowledge Workers](../../personas/knowledge-workers.md)
- [Researchers & OSINT Analysts](../../personas/researchers-osint.md)

---

## E2E Tests

### E2E (TypeScript)

- planned: `extensions/browser/e2e/items.spec.ts::pickOneOutlinesSiblings`
- planned: `extensions/browser/e2e/items.spec.ts::fieldMapAppliedAndToggled`
- planned: `extensions/browser/e2e/items.spec.ts::scopeBarOffersThreeScopes`
- planned: `extensions/browser/e2e/items.spec.ts::selectAllOnPageStagesItems`
- planned: `extensions/browser/e2e/items.spec.ts::acrossPagesStagesAllItems`
- planned: `extensions/browser/e2e/items.spec.ts::cancelKeepsStagedItems`
- planned: `extensions/browser/e2e/items.spec.ts::failedPageListedWalkContinues`
- planned: `extensions/browser/e2e/items.spec.ts::pageLimitStopsWithNote`
- planned: `extensions/browser/e2e/items.spec.ts::itemLimitStopsAt200`
- planned: `extensions/browser/e2e/items.spec.ts::limitsLowerableNotRaisable`
- planned: `extensions/browser/e2e/items.spec.ts::failedPageNotRetriedAutomatically`
- planned: `extensions/browser/e2e/items.spec.ts::captureAbove50AsksConfirmationWithEmbeddingKind`
- planned: `extensions/browser/e2e/items.spec.ts::sixthWalkInADayRefused`
- planned: `extensions/browser/e2e/items.spec.ts::batchPastDailyLimitRefusedWhole`
- planned: `extensions/browser/e2e/items.spec.ts::dailyLimitsLowerableNotRaisable`
- planned: `extensions/browser/e2e/items.spec.ts::batch312StopsAtWalkAndDailyLimitsCountedCalls`
- planned: `extensions/browser/e2e/items.spec.ts::pagesLoadOneAtATimeWithDelay`
- planned: `extensions/browser/e2e/items.spec.ts::crossOriginNextAsksOrStops`
- planned: `extensions/browser/e2e/items.spec.ts::loadMoreDrivenInPlace`
- planned: `extensions/browser/e2e/items.spec.ts::nothingSentBeforeCaptureN`

### E2E (Go)

- planned: `test/integration/us0425_list_items_test.go::TestUS0425_ItemCapturesLinkedToOneListObject`
- planned: `test/integration/us0425_list_items_test.go::TestUS0425_RecollectStagesOnlyNewItems`
