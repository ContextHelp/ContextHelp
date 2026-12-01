# Composition by form (P4c), 2026-12-01

The [composition eval](2026-12-01-compose-eval.md) left `compose` failing the
structure line (0.18 of 0.80; every intent under 0.60), contradictions
surfaced (0.57) and updates surfaced (0.78). This is what the judge said, what
changed in the form of each structure, what the appendix cost and bought, and
what the relations are limited by. The bar is `DefaultBar`, unchanged. Writer:
`qwen3:4b-instruct-2507-q4_K_M` through the tunnel; judges
`nvidia/nemotron-3.5-super-vl:free` (main) and
`nvidia/nemotron-3-ultra-550b-a55b:free` (second).

## The judge, checked first

The eval keeps the judge's reasoning with each verdict (`Rub.Reason`) and the
controls went from 6 to 13 handwritten responses, adding a fact, an overview
and a comparison, each good and bad, and a good comparison that flags no
relation. Both judges grade 26 of 26 as expected (a good response 4 or more, a
bad one 2 or less), with the original rubric:

- Credits and quotes are not penalised: the good controls carry a quote and a
  `[ref:...]` under every statement and score 5 from both judges.
- A good form that flags no relation still scores 5 (control c13): the
  relations are asked on their own line.
- The bad forms score 1 or 2: a bare list of passages, aspects named after
  entities and repeated, a comparison that alternates its subjects.

So the judge is not miscalibrated and the rubric is unchanged. The reasons it
gave for the 40 English compose responses of the first run were the form
itself: a bare "Other passages" list (about a third), entity-tag sections with
repeats, a comparison with no aligned aspects and no "what differs", a timeline
out of order or ending in undated narrative, a thread about something else, and
an answer padded with irrelevant detail. Two things leak into the score, and
were left as they are: the judge sees the statements the response should flag,
and says so when a fact answer smooths a conflict; and it reads only the first
12,000 characters, where the old responses ran 17,400 on average (the new ones
11,500).

The free tier of OpenRouter allows 1,000 requests a day for the account, all
models together: the runs of this work used it up (HTTP 429, `x-ratelimit-remaining: 0`,
reset at 2026-12-02 00:00 UTC), after the last judged run below.

## What changed in the form

| Structure | Before | Now |
|---|---|---|
| answer | up to three sentences, a thread block, 6 passages | the answer (2 sentences), then "Supporting evidence" (2), a thread only when a statement states a side of it, 2 passages |
| brief | lead, facts grouped by entity, appendix of 80 passages | lead, aspects the writer names (10 at most, 6 statements each, labels that read alike merged), passages placed under the aspect they share a figure or a word with, else "Also in the sources" |
| timeline | entries by the source's date, undated last | strict chronology by the date the passages state (ISO, month or year), a plan not placed at its date, passages merged in at their date, "Undated" last |
| changes (new) | a timeline | "What changed": the earlier value, then the current one, with date, source and quote; the writer's changes after |
| comparison | statements by aspect, led by their entity | every subject under every aspect in the same order, "no statement in the sources" for a silent subject, "What differs" written per aspect in its own call |
| conflicts | threads, the writer's disagreements, open questions | the same; a conflict between statements with no figure to differ is not shown |

Code, not the model, does: the dates, the subject of a comparison (its words,
its entities, the statements and documents it cites), the removal of "as stated
in source 12", repeats (nearly the same words, or only quotes already printed),
statements about something else when the set holds enough that are about the
question, the bounds of a section (counted in `trimmed`), and every quote and
credit.

## The appendix: recall against form

Same corpus, English instance, 40 requests; structure fit is the main judge's
share of 4 or more (the second judge agrees on pass or fail for 24 of 28).

| Variant | Placed passages | Recall | Items quoted | Structure fit (judge) |
|---|---|---|---|---|
| Appendix of 80 passages after the sections (before) | 80 | 0.86 | 0.85 | 0.18 |
| Same, the appendix stripped | 0 | 0.78 | | |
| Folded in place, brief 6 and timeline 6, answer 3 | 6 to 12 | 0.73 | 0.66 | 0.55 |
| Folded in place, brief 12 and timeline 8 | 12 | 0.70 | 0.63 | 0.55 |
| Folded in place, brief 30 and timeline 30, comparison 20 | 20 to 30 | 0.80 | 0.74 | 0.63 |
| Folded in place, brief 60 and timeline 50, 3 quotes a statement | 60 | 0.84 | 0.79 | not judged (quota) |

The form does not cost recall once the passages are placed where they belong:
more placed passages raised both recall and the structure fit (the judge reads
the relations a response states inside its structure score). What recall costs
is length: the fat topics (a brief on the French Revolution, on high-speed
rail, on the Games) have far more statements than a document can print, which
`not_written` and `trimmed` count.

## Relations

The claim links cover almost none of the expected relations. For the 58
relation cases of the corpus (a relation counts once per request that expects
it), 41 have both sides in the knowledge set and 2 are in one thread:

| Intent | Cases | Both sides in the set | Both in one thread |
|---|---|---|---|
| fact | 8 | 5 | 1 |
| overview | 9 | 7 | 0 |
| timeline | 8 | 5 | 0 |
| comparison | 6 | 5 | 0 |
| changed | 16 | 9 | 0 |
| open | 11 | 10 | 1 |

The linker's own pairs, asked directly (`consolidation-eval linkprobe`, the
sentence of each expected side as a claim, 40 distinct relations):

| Model | Pairs the prefilter (cosine 0.75) admits | The 27 updates and contradictions stored as a link | Typed as expected | Time for 40 pairs |
|---|---|---|---|---|
| `qwen3:4b-instruct-2507-q4_K_M` | 12 of 40 (updates 3 of 16, contradicts 5 of 11) | 17 | 9 (updates 1 of 16, contradicts 8 of 11) | 53 s |
| `qwen3.8:27b-q4_K_M` | the same 12 (the embedding is the same) | 16 | 8 (updates 3 of 16, contradicts 5 of 11) | 13 min 12 s |

The two models give the same verdict on 20 of the 40 pairs.

An update is typed `contradicts` when no claim carries its date (`order_unknown`),
which is why the updates are rarely typed as updates here. The prefilter is the
limiter, not the judge: a link needs the two claims to share an entity and a
cosine over 0.75, and the same fact in two languages embeds at 0.2 to 0.9. A
bigger link model does not move the cosine. The writer's relation pass (one more
call per document, over the best 40 statements) found what the links missed:

| | Before (4B, appendix) | Now (English / French) |
|---|---|---|
| contradictions surfaced | 0.57 | 0.67 / 0.63 |
| updates surfaced | 0.78 | 0.83 / 0.77 |

What still limits them is coverage: of the 27 contradiction cases, 6 have a side
the consolidate set does not hold (a claim never extracted, such as the 92 metre
length of the footbridge; a set built for the Louvre and Notre-Dame that holds
only Notre-Dame), and a response flags a relation only when it carries both
items.

## Candidate admission for links (structure)

The prefilter was the limiter, so a pair under `min_cosine` is now also judged
when its two claims state different values of one measurement (`numnorm.Figures`:
money, length, area, power, percent, duration; `numnorm.Counts`: the same noun
counted, first five letters) and the cosine reaches `structure_min_cosine` (0.5).
Dates are not a kind: they were measured and dropped. `consolidation-eval
linkprobe` judges the 40 relations and 752 same-topic pairs of two documents
that no relation covers (`qwen3:4b-instruct-2507-q4_K_M`, 1.65 s a pair):

| Rule | Updates (16): candidates / link / expected | Contradicts (11): candidates / link / expected | Complements (13) | Unrelated (752): candidates / judged a conflict | Pairs (calls) |
|---|---|---|---|---|---|
| cosine 0.75 (before) | 3 / 2 / 0 | 5 / 2 / 2 | 4 | 20 / 4 | 32 (4) |
| cosine 0.50 alone | 14 / 11 / 3 | 10 / 4 / 4 | 11 | 128 / 28 | 163 (21) |
| cosine 0.75 or structure 0.50 | 11 / 8 / 3 | 8 / 4 / 4 | 4 | 40 / 10 | 63 (8) |

Candidate recall for updates and contradictions goes from 8 of 27 to 19 of 27.
Of the 10 unrelated pairs judged a conflict, 6 are real updates the fixtures do
not list (budget 4.2 M then 5.4 M euros; a bridge of 86 then 92 m; 18 then 20 MW;
a cost of 394 then 320 million euros; the Eiffel height; Eurostar passengers),
4 are Olympics dates or medal counts against the Paralympics or the opening ceremony (3 admitted by cosine, 1 by structure). Counting dates as
a kind added 9 false `contradicts` edges (award date against start date, Games
against Paralympics) on the scratch instance. Types read `contradicts`, not
`supersedes`, for updates because the fixture claims carry no `as_of`.

### The ceiling is upstream

On the scratch instance (57 objects, 346 claims) both claims of a relation exist
for 10 of the 40 relations, and only 2 of those 10 share a canonical entity. A
link can reach at most 2 of 40 through the real pool whatever the admission rule.
Re-running `claim_link` over it gives the same edges with the rule off and on
(19 or 20 complements, 11 `contradicts`, 9 duplicates, 17 calls, 62 to 94 s):
no pair of that pool states two values of one measurement. Compose's lines are
unchanged (deterministic, both languages pooled, no judge): contradictions 0.65,
updates 0.80, item recall 0.82, items quoted 0.77. Raising them needs claims for
both sides to be extracted and the entities to merge (the extraction and entity
side), not a wider prefilter.

## Where it stands

Deterministic lines of the last full run, 3 quotes a statement (the judge was not available: its daily quota was used up). Open questions are bounded at 10 since; a bound of 6 cost the open intent 0.13 of recall, so 10 is a guess the judge has not seen:

| Line | Bar | English | French |
|---|---|---|---|
| item recall | 0.80 | 0.84 | 0.80 |
| recall, English / French items | 0.75 | 0.82 / 0.81 | 0.77 / 0.76 |
| document precision | 0.80 | 0.85 | 0.83 |
| contradictions surfaced | 0.80 | 0.67 | 0.63 |
| updates surfaced | 0.80 | 0.83 | 0.77 |
| answer in instance language | 0.95 | 0.97 | 0.97 |
| statements credited | 0.90 | 0.97 | 0.97 |
| items quoted and attributed | 0.80 | 0.79 | 0.75 |
| fat topics | 0.90 | 0.93 | 0.86 |

Last judged run (English, folded 30 and 30): structure fit 0.63 overall; per
intent fact 0.75, overview 0.62, timeline 1.00, comparison 0.67, changed 0.33,
open 0.25. The judge's reasons for the failures: unrelated facts in the changes
and in the briefs (fixed since by the topic filter and the change filter),
non-contradictions printed as conflicts (fixed since by the figure rule), and
sets that do not hold what the question names.

## Reproduce

```sh
go build -tags fts5 -o /tmp/ceval ./internal/eval/consolidation/cmd/consolidation-eval
/tmp/ceval run -work $W -label p4c -instance-label p4b -skip-ingest ...   # as the runbook
JUDGE=1 aps run judge-cloud --quiet --no-redact -- /tmp/ceval score -work $W -label p4c \
  -judge-endpoint https://openrouter.ai/api/v1 -judge-key-env OPENROUTER_API_KEY \
  -judge-model nvidia/nemotron-3.5-super-vl:free -judge-model2 nvidia/nemotron-3-ultra-550b-a55b:free
/tmp/ceval linkprobe -work $W -llm-model qwen3.8:27b-q4_K_M
```
