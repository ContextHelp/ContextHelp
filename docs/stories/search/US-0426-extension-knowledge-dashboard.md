---
status: paper
---

# US-0426: Browse the Knowledge Base from the Browser Extension

**System Types:** ctxt, dpkms (self-hosted)
**Personas:** [Knowledge Workers](../../personas/knowledge-workers.md), [Researchers & OSINT Analysts](../../personas/researchers-osint.md)

---

## User Goal

As a knowledge worker or researcher, I want a full-tab view in the browser extension where I browse, search and review my knowledge base (home, objects, entities, lists, inbox, activity), using the same components and profile as the capture sidebar, so that the place where I capture is also the place where I work with what I captured.

---

## Context

The knowledge pages of the dpkms web UI (`web/ui`: home, objects, object detail, search, jobs) and the capture sidebar of the browser extension overlap: both list objects, search, show related objects and switch profiles. Keeping two knowledge UIs means two designs that drift. The extension takes over the knowledge dashboard role: a full-tab extension page that runs the sidebar's views at full width, adds the pages a sidebar has no room for, and talks to the server over the same HTTP API.

Delivery is in two steps. The first extension release ships no dashboard page, but is built dashboard-ready: shared UI and data layers, generic worker contracts, one navigation model, additive entrypoints, shared live state, and server responses that a dashboard can extend without change. The dashboard page itself follows in a later release and adds a page, not a refactor.

Out of scope for the dashboard: sign-in, invite, shared-viewer and admin pages. They stay in the web UI. The knowledge management requirements of [webui.md](../../ctxt/webui.md) land in the extension dashboard instead.

---

## Delivery Status

Paper. Neither the readiness layers nor the dashboard page exist. The extension ships a popup prototype; the sidebar that replaces it is not built.

---

## Acceptance Criteria

### Dashboard readiness (first extension release)

- [ ] UI composites (stance picker, stance badge and bar, profile switcher, object row, related list, search box, tag chips, autocomplete) take data and callbacks as props, read no sidebar state and assume no panel width (`unit-only`)
- [ ] Data hooks and stores (search, object, entity, profiles, captures, jobs, session) run over worker calls, cache by profile and query, and mount in any extension page with one provider; no hook imports from a page entrypoint (`unit-only`)
- [ ] Worker contracts cover search with facets, cursor, limit and sort; object get, patch with `If-Match` and history; entity get and backlinks; list get; job list; a method whose server side is not built returns a typed not-supported result and the UI hides that feature (`unit-only`)
- [ ] Every view is a route component on one router (`#/objects/:id`, `#/entities/:slug`, `#/browse?q=`, `#/lists/:id`); a single `navigate(target)` decides where a target opens, and the omnibox, context menus and "open" links all go through it
- [ ] An extension page can be added without new permissions and without a hard-coded page list outside the entrypoints directory; content security policy and styles cover any page there (`unit-only`)
- [ ] The live event stream, captures, active profile and settings are shared modules; one page's stream does not assume it is the only consumer (`unit-only`)
- [ ] Server responses built for the first release return cursors or pagination, facet-compatible field names and an object `version`, and `PATCH` honours `If-Match`, so dashboard additions extend them without change
- [ ] The sidebar's route components (object, related, this-page lists) mount inside a generic full-width container with hash history and pass (`unit-only`)

### Dashboard page (later release)

- [ ] A full-tab extension page opens from the sidebar, the omnibox and "open" links without asking for any new permission
- [ ] Home opens as the dashboard's landing page, scoped to the active profile
- [ ] Browse and search lists objects with facets and cursor paging, scoped to the active profile
- [ ] Object detail shows the object with its stance and stance history, and lets the user change the stance; an edit sent with a stale version is refused with a conflict message and no change
- [ ] On an object shared with the user by someone else, object detail shows no stance, no stance history and no stance picker
- [ ] Entity view shows the entity and its backlinks
- [ ] Lists and collections, the inbox and job activity each have a page
- [ ] The navigation and the profile switcher are on every page; switching the profile refetches the page's data
- [ ] A deep link (`#/objects/:id`, `#/entities/:slug`, `#/browse?q=`, `#/lists/:id`) opens the same view in the dashboard, and `navigate(target)` opens targets there once the dashboard registers
- [ ] The dashboard reuses the sidebar's components and worker calls and the same design tokens; no sign-in, invite, shared-viewer or admin page is added
- [ ] A secondary "open in dpkms UI" link appears only when the server serves `/ui/`

### Other clients and the web UI (remaining)

- [ ] The future of the overlapping web UI pages (retire, keep as a fallback for browsers without the extension, or reduce `web/ui` to sign-in, invite, shared views and admin) is recorded in its own decision record; until then the web UI knowledge pages are frozen, not extended (`manual-only`)
- [ ] The dashboard page ships for Chrome and Firefox from the same codebase as the sidebar (side panel on Chrome, sidebar on Firefox); Safari users keep the web UI knowledge pages until the extension is ported to Safari (`manual-only`)

---

## Implementation Notes

### Routes

| Route | View |
|-------|------|
| `#/` | home |
| `#/browse?q=` | browse and search |
| `#/objects/:id` | object detail |
| `#/entities/:slug` | entity |
| `#/lists/:id` | list or collection |

The sidebar runs the same routes with in-memory history; the dashboard runs them with hash history.

### Rules

- The worker is the only HTTP caller; pages call the worker, except for the live event stream, which pages own.
- Server capabilities the dashboard consumes already exist or are planned elsewhere: facet search, named cursors, resurfacing.

---

## Open Questions

- What happens to the overlapping dpkms web UI pages (home, objects, object detail, search, jobs): retire, keep as a fallback for browsers without the extension, or reduce `web/ui` to sign-in, invite, shared views and admin. This touches `web/ui`, `ctxt ui` and [webui.md](../../ctxt/webui.md) and needs its own decision record.
- Safari users have no dashboard until the extension is ported to Safari; this weighs on the web UI decision above.

---

## Related Stories

- [US-0423: Record a Stance on Captures and See It Again on Revisit](../capture/US-0423-stance-highlights.md) -- stance and history shown and edited in object detail
- [US-0424: Capture Assist in the Browser](../capture/US-0424-capture-assist.md) -- the sidebar components the dashboard reuses
- [US-0425: Capture List and Grid Items, One Page or Across Pages](../capture/US-0425-list-item-capture.md) -- list objects shown on the lists page
- [US-0207: Browser Tab and Element Capture](../capture/US-0207-web-tab-capture.md) -- the captures the dashboard browses
- [US-0407: Source-Scoped Metadata Facet Search](./US-0407-metadata-facet-search.md) -- facets in browse and search
- [US-0409: Named Cursor for Incremental Retrieval](./US-0409-named-cursor-incremental-retrieval.md) -- cursor paging
- [US-0413: Resurface Knowledge Objects by Profile Relevance](./US-0413-resurface-by-profile-relevance.md) -- resurfacing, a server capability the dashboard consumes
- [US-0020: Apply Focus Profile to Search](./US-0020-apply-focus-profile-to-search.md) -- profile-scoped search

---

## Personas

- [Knowledge Workers](../../personas/knowledge-workers.md)
- [Researchers & OSINT Analysts](../../personas/researchers-osint.md)

---

## E2E Tests

### E2E (TypeScript)

- planned: `extensions/browser/e2e/navigation.spec.ts::omniboxAndLinksGoThroughNavigate`
- planned: `extensions/browser/e2e/dashboard.spec.ts::opensWithoutNewPermission`
- planned: `extensions/browser/e2e/dashboard.spec.ts::homeOpensScopedToProfile`
- planned: `extensions/browser/e2e/dashboard.spec.ts::browseWithFacetsAndCursor`
- planned: `extensions/browser/e2e/dashboard.spec.ts::objectDetailStaleStanceEditRefused`
- planned: `extensions/browser/e2e/dashboard.spec.ts::sharedObjectShowsNoStance`
- planned: `extensions/browser/e2e/dashboard.spec.ts::entityShowsBacklinks`
- planned: `extensions/browser/e2e/dashboard.spec.ts::listsInboxActivityPages`
- planned: `extensions/browser/e2e/dashboard.spec.ts::profileSwitchRefetches`
- planned: `extensions/browser/e2e/dashboard.spec.ts::deepLinksOpenSameView`
- planned: `extensions/browser/e2e/dashboard.spec.ts::noAuthOrAdminPages`
- planned: `extensions/browser/e2e/dashboard.spec.ts::dpkmsUiLinkOnlyWhenServed`
- planned: `extensions/browser/src/routes/dashboard-ready.test.tsx::sidebarRoutesMountFullWidth`

### E2E (Go)

- planned: `test/integration/us0426_dashboard_ready_test.go::TestUS0426_ResponsesPaginatedVersionedIfMatch`
