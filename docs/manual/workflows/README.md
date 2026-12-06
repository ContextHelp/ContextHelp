# Core Workflows

Use this section when you want task-oriented execution, regardless of persona.

## Choose the right chapter

| If your goal is to... | Start here |
|---|---|
| Bring new content into the system | [`ingestion-capture.md`](./ingestion-capture.md) |
| Capture one URL, file, stdin or clipboard, and see how the server picks the pipeline | [`capture-content.md`](./capture-content.md) |
| Watch the clipboard and directories while you work | [`watch.md`](./watch.md) |
| Send the tabs open in a browser profile | [`browser-tab-capture.md`](./browser-tab-capture.md) |
| Send a browser profile's history, or backfill a time range | [`browser-history-capture.md`](./browser-history-capture.md) |
| Keep sites out of browser capture; browser and platform support | [`browser-capture-filter.md`](./browser-capture-filter.md) |
| Capture browser tabs and history on a timer (macOS) | [`browser-capture-schedule.md`](./browser-capture-schedule.md) |
| Record video calls + transcribe + frame-OCR | [`meeting-capture.md`](./meeting-capture.md) |
| Expose the graph to AI agents | [`mcp-agents.md`](./mcp-agents.md) |
| Verify and improve extraction quality | [`enrichment-processing.md`](./enrichment-processing.md) |
| Build auto-refreshing profiles for entities or organizations | [`entity-auto-enrichment.md`](./entity-auto-enrichment.md) |
| Retrieve relevant context fast | [`search-retrieval.md`](./search-retrieval.md) |
| Select by several tags and a time window (`--tagged`, `--since`) | [`tag-and-date-filters.md`](./tag-and-date-filters.md) |
| Make `find` search by meaning, or point one run at a remote embedding endpoint | [`semantic-search.md`](./semantic-search.md) |
| See what a search considered, and why results were cut | [`search-graph.md`](./search-graph.md) |
| Open the web UI of a protected or public instance in a browser | [`web-ui-sign-in.md`](./web-ui-sign-in.md) |
| Share a contact network with colleagues and partners: audiences, share policies, grants | [`sharing.md`](./sharing.md) |
| Restrict which namespaces a caller may read from a protected or public instance | [`namespace-grants.md`](./namespace-grants.md) |
| React to new objects from an external program: the event stream and catch-up | [`event-listener.md`](./event-listener.md) |
| Produce briefs, plans, and summaries | [`composition-reporting.md`](./composition-reporting.md) |
| Write from a free instruction ("into 10 slides", "a cold email"), store the result, keep private objects from a hosted model | [`content-free-prompt.md`](./content-free-prompt.md) |
| Fill a template (a personalised email) only from facts your knowledge supports | [`content-template-fill.md`](./content-template-fill.md) |

## Recommended execution order

`Ingestion -> Enrichment -> Search -> Composition`

This is the default chain for reliable output quality.

## Workflow contract

Each workflow chapter includes:

1. Goal and scope
2. Prerequisites
3. Step-by-step command flow
4. Output validation checklist
5. Common failure modes and fixes
6. Story alignment to `US-XXXX` references

## Runtime vs story targets

Some stories define future contracts (for example, explicit query-schema or RSQL-native endpoints). Workflow chapters call out where behavior is current-runtime versus story-target so you can build safely without guessing.
