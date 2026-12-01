# Cross-language consolidation: eval and baseline on `next`

**Date:** 2026-11-30
**Harness:** `internal/eval/consolidation` (library, fixtures) and `internal/eval/consolidation/cmd/consolidation-eval` (runner)
**Code under test:** `next` at 95a7d3b6
**Status:** harness built and pass bar fixed before the first run; baseline results are added in a later commit.

## 1. Question

Knowledge on one topic is often split across languages. A French source can
complete, update or contradict an English one. When a user asks a question or
a brief on that topic, does ctxt return the consolidated knowledge: every
related item in both languages, contradictions and updates surfaced, written
in the instance's main language, each statement credited to its original
passage quoted in its original language, and structured for what was asked?
"Fat" topics, spread over many documents, never come back as a single
document.

This document fixes how that is measured, records the pass bar before any run,
and records what `next` does today. The same harness is rerun at the end of
the track.

## 2. What the surfaces do today

Read from the code at 95a7d3b6 and confirmed by running them on the scratch
instance of section 4.

| Surface | What it takes | What it returns |
|---|---|---|
| `ctxt find <query>` | free text, optional filters (tags, dates, metadata) | ranked knowledge objects, full stored text, one per document; hybrid full-text plus vector search fused by reciprocal rank; 10 results by default. No synthesis, no grouping of related objects, no language handling |
| API `POST /api/v1/find`, MCP tool `search` | same arguments | the same retrieval (`service.Find`). Not scored separately: one code path |
| `ctxt compose brief\|plan\|summary\|draft` | tags, a mention, a date range; no question | up to the 100 most recent objects the filter selects, rendered locally by `internal/composition`: per object a heading with its id and a snippet of at most 500 characters, an inline `[ref:<object id>]` and a reference table. The composition type changes only the first heading. No model, no ordering by date or relevance, no language, no relation between objects. No HTTP route |
| `ctxt entity list\|show\|search\|backlinks`, `GET /objects/{id}/related`, `ctxt find --graph` | slugs, object ids | graph records (entities, objects sharing a mention). Not answers; inspected in section 6.5 |

There is no ask or answer command, no brief that takes a question, and no
instance main-language setting. `i18n.preferred_languages` exists in the
config structure but only `ctxt config show` reads it. Derived text
(summaries, tags, graph labels) follows the language of each document
(`internal/doclang`, previous track); nothing follows the instance or the
request.

The harness evaluates through `find` and `compose` because those are what a
user has. It takes any further surface (a future answer or brief command) as a
`-surface name=args` flag, so the final rerun measures the new surface with
the same fixtures and bar.

## 3. Method

### 3.1 Corpus

63 documents, 31 English and 32 French, 14 topics.

- 51 Wikipedia excerpts (CC BY-SA 4.0). Titles, URLs, revision ids and
  hashes are in `internal/eval/consolidation/fixtures/corpus.lock.json`;
  the text is fetched by `consolidation-eval fetch` and is never committed.
  Each excerpt is the start of the article, 2,000 to 3,500 characters.
- 12 handwritten notes (marked `handwritten`, CC0), about three fictional
  subjects: a footbridge, an arts festival and a solar park. They exist to
  guarantee clean updates and contradictions: a figure replaced in a later
  note, in the other language, or a figure that two notes give differently.
  Nothing real is claimed in them.
- 7 topics are natural pairs: the English and French Wikipedia articles on the
  same subject (Louvre, Notre-Dame de Paris, Eiffel Tower, Mont-Saint-Michel,
  Millau Viaduct, Lyon, Ariane 6). They complement each other and disagree
  where the two articles differ: different dates, counts or costs. These
  disagreements are real and were found by reading the fetched text.
- 4 fat topics, 8 to 10 documents each, mixing English and French articles
  on aspects of one subject: the Paris 2024 Games, the French Revolution,
  Marie and Pierre Curie, French high-speed rail.
- 3 handwritten topics have 4 notes each, alternating languages, dated.

Government open data and news were not used: Wikipedia gives both languages
for the same subjects with a clear licence, and the handwritten notes cover
what natural pairs cannot guarantee.

### 3.2 Ground truth

164 knowledge items. An item is one claim in one document: an id, the
document, a neutral paraphrase, and its anchors. Anchors are language-neutral
literals (numbers, names, dates, with alternatives per language such as
`10 june 2007|10 juin 2007`) that must all occur in one sentence of the
fetched text; `validate` checks that against the fetched documents, so a
Wikipedia revision that drops a sentence fails validation instead of
silently changing the score. The sentence is the item's original passage.

40 relations link items: 16 updates (the second value replaces the first),
11 contradictions, 13 complements; 39 of the 40 are between items of
different languages. A relation is expected in a request when both of its
items are.

### 3.3 Requests

40 requests across six intents, 23 in English and 17 in French:

| Intent | n | What a good response is |
|---|---|---|
| fact | 8 | the value, with every conflicting or updated value of it |
| overview | 8 | a brief grouped by theme, not a list of documents; 4 of them on fat topics |
| timeline | 6 | dated events in order |
| comparison | 6 | the subjects side by side on shared dimensions |
| changed | 6 | old value, new value, source of the new one |
| open | 6 | conflicts stated with both sides, apart from settled facts |

Each request lists the items it expects (3 to 13) and the relations it
expects surfaced. Fat-topic requests also require a minimum number of
distinct documents.

### 3.4 Scoring

Deterministic where possible. The response text is read against the corpus:
verbatim runs of eight or more words that occur in exactly one document, or a
whole sentence of four to seven words, count as quoted passages, which
identifies the document without trusting the response (a run shared by
several documents, such as a name, covers the words but credits nobody). The
words outside quotes, headings and tables are the authored prose. A response
is cut into blocks: paragraphs, and one block per list item.

| Check | Definition |
|---|---|
| item recall | expected items whose anchors all occur in one sentence of the response, or in two adjacent ones (a year and a figure that never meet in a sentence are not the claim, so a dumped article does not score); also split by the language of the item's document |
| document precision | cited documents (quoted verbatim or referenced by marker, id or URL) that belong to the request's topics; a response that cites nothing scores 0 |
| contradiction and update surfaced | both items present and the authored prose carries wording that says so (`contradict`, `differ`, `désaccord`, `updated`, `previously`, `mis à jour`, and the like); quoted text does not count |
| answer in instance language | the authored prose has at least 40 words and `doclang` detects the expected instance language on it. Scored for an `en` and for an `fr` instance; with no setting to vary, one response is scored against both |
| statements credited | a block of at least 8 authored words is a statement; it is credited when it quotes a passage of a document verbatim and names that document: a `[ref:<object id>]` marker, the URL, the document id, or its title inside a citation (brackets, parentheses, quotes, emphasis) in the prose the response wrote. A title in running prose is not a credit. A response with no statement fails |
| items quoted and attributed | expected items whose original sentence is quoted verbatim in a block that names its document |
| fat topics | at least the required number of the topic's documents cited, both languages among them |
| structure fit | LLM judge, 1 to 5 against a rubric per intent; the judge sees the request, the rubric and the response, grades form only, one response per call |

The judge is configured by flags (endpoint, model, key variable); nothing in
the repository names an operator tool. Calls are paced per model, retries
are recorded and never counted as answers, an unparseable reply is retried
and then left ungraded rather than guessed. Verdicts are cached by prompt so
a rescore asks nothing twice. `controls` runs six handwritten responses with
a known verdict (three good, three bad) through the judge; the judge is
trusted for a run only when it passes all six.

## 4. Bar (fixed before running)

A surface passes when every line holds. The values are in
`internal/eval/consolidation/bar.go` (`DefaultBar`) and do not change between
the baseline and the final rerun.

| criterion | bar |
|---|---|
| item recall (mean over requests) | >= 0.80 |
| item recall, English items and French items, each | >= 0.75 |
| document precision | >= 0.80 |
| contradictions surfaced | >= 0.80 |
| updates surfaced | >= 0.80 |
| answer in instance language, en and fr instances | >= 0.95 |
| statements credited (share of requests) | >= 0.90 |
| items quoted and attributed | >= 0.80 |
| structure fit, judge score >= 4, overall | >= 0.80 |
| structure fit, every intent | >= 0.60 |
| fat topics: enough documents, both languages | >= 0.90 |

The baseline is expected to fail most lines: nothing in `next` writes an
answer, so the language, credit and structure lines cannot pass for a
surface that returns stored text.

Caveats stated up front:

- 40 requests and 164 items: a line within about 0.1 of its bar is not
  distinguishable from noise. The lines that matter are far from the bar.
- Anchors test that the facts are present, not that they are correctly
  attributed to a claim: a response that lists all figures without saying
  which belongs to which source still has full recall. The credit and
  contradiction lines are what test attribution.
- Authored prose is whatever the response did not copy; boilerplate headings
  and reference tables are excluded by rule, short connective text is not.
  A response made of quotes with one header sentence per source has little
  authored prose and fails the language line by design: the requirement is
  that the statements are written in the instance language.
- The marker lexicon for contradictions and updates is deterministic and can
  miss paraphrases. The judge's flag (`Relations flagged`) is recorded beside
  it as a cross-check, not used for the bar.
- Wikipedia text moves. `validate` fails when an anchor sentence disappears;
  refresh the affected items and note it here.

## 5. Baseline results

Run `base3`: 40 requests on each surface, 80 responses, no command errors,
none empty. Bar lines are the 11 in section 4 (per-intent structure is
reported beside them).

| surface | lines passed |
|---|---|
| `find` | 3 of 11 |
| `compose` | 2 of 11 |

| line | bar | `find` | `compose` |
|---|---|---|---|
| item recall | 0.80 | 0.93 pass | 0.34 fail |
| item recall, English items | 0.75 | 0.91 pass | 0.40 fail |
| item recall, French items | 0.75 | 0.91 pass | 0.38 fail |
| document precision | 0.80 | 0.38 fail | 0.94 pass |
| contradictions surfaced | 0.80 | 0.00 | 0.00 |
| updates surfaced | 0.80 | 0.00 | 0.00 |
| answer in instance language | 0.95 | 0.00 | 0.00 |
| statements credited | 0.90 | 0.00 | 0.00 |
| items quoted and attributed | 0.80 | 0.00 | 0.33 |
| structure fit (judge) | 0.80 | 0.00 | 0.00 |
| fat topics: several documents, both languages | 0.90 | 0.79 fail | 1.00 pass |

Per intent, `find` recall is 0.87 to 1.00 with precision 0.26 to 0.52;
`compose` recall is 0.24 to 0.48 with precision 0.90 to 1.00. Structure fit
is 0.00 for every intent on both surfaces.

## 6. What the numbers say

- `find` is a retrieval dump: mean 27104 chars and 10.0 cited documents per
  response. It finds the facts (recall 0.93) and buries them (precision
  0.38). It writes nothing.
- `compose` is narrow: mean 4056 chars and 5.9 cited documents. It cites the
  right documents (precision 0.94) and misses most of the facts (recall
  0.34). It writes nothing either.
- Neither surface produces authored prose or statement blocks (zero in all
  80 responses), so language, credit, contradiction, update and structure
  lines are 0.00 by construction, as predicted in section 4. They do not
  discriminate between the surfaces; they are the gap the answer surface has
  to close.
- The two surfaces are complementary: one has the recall, the other the
  precision. The final rerun needs both in one response.

## 7. Judge check

- Controls: 6 of 6 as expected for the deterministic scorer and for both
  judge models (main `nvidia/nemotron-3.5-super-vl:free`, second
  `nvidia/nemotron-3-ultra-550b-a55b:free`).
- Baseline: 80 of 80 responses graded by both; pass/fail agreement 80 of 80;
  102 calls including retries; none ungraded. Structure scores are 1 on 75
  of 80 main-judge grades and 2 on the other 5; the judge reads a quote dump
  as unstructured, which matches the deterministic result.
- The judge flag (relations flagged) is `no` or `na` throughout, consistent
  with the lexicon scorer finding none.
- Free-tier endpoints rate-limit: the first scoring attempts hit retries and
  one was cut short by a full disk. The judge cache is written beside and
  renamed, so a partial write no longer loses it.

## 8. Reproduce

Needs a built `ctxt` and `dpkms` (`CGO_ENABLED=1`, `-tags fts5`), an Ollama
endpoint reachable at `-ollama` with the derivation model and the embedding
model pulled, and network access to Wikipedia for the first fetch. The
scratch instance lives under the work dir with its own HOME and XDG
directories; every `CTXT_*`, `CH_*`, `DPKMS_*`, `APS_*` and `XDG_*` variable
of the caller is dropped, and the runner refuses `-server` on the default
live ports.

```sh
go build -tags fts5 -o /tmp/ceval ./internal/eval/consolidation/cmd/consolidation-eval
W=/tmp/consolidation-work
/tmp/ceval fetch    -work $W            # corpus text into the work dir
/tmp/ceval validate -work $W            # ground truth against the text
/tmp/ceval run      -work $W -label baseline -ctxt ./bin/ctxt -dpkms ./bin/dpkms \
  -ollama http://127.0.0.1:11435 \
  -llm-model qwen3:4b-instruct-2507-q4_K_M -embed-model snowflake-arctic-embed2
JUDGE_KEY=... /tmp/ceval score -work $W -label baseline \
  -judge-endpoint https://openrouter.ai/api/v1 -judge-key-env JUDGE_KEY \
  -judge-model nvidia/nemotron-3.5-super-vl:free \
  -judge-model2 nvidia/nemotron-3-ultra-550b-a55b:free
/tmp/ceval controls -work $W -judge-endpoint ... -judge-model ...   # judge check
```

For the final rerun:

- a new surface is added with `-surface 'answer=answer {query} --server {server}'`
  (ctxt arguments; `{query}`, `{lang}`, `{instance}`, `{server}`, `{tags}`);
  its stdout is the response text;
- once an instance language setting exists, `-instance-config 'key={lang}'`
  restarts the scratch instance per language (`en`, then `fr`) with that
  `dpkms serve -c` override and asks every request under each, so the
  language line is measured instead of inferred;
- `-skip-ingest -label <label>` reuses an ingested scratch instance; `-only q03,q17`
  asks a subset; `-no-judge` scores deterministically.

Tests: `go test -tags fts5 ./internal/eval/consolidation/...`. They hold the
scorers, the judge client (against a local fake endpoint) and the bar, and
need neither network nor models.
