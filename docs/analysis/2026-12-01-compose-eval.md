# Composition eval (P4b), 2026-12-01

The consolidation eval ([baseline](2026-11-30-consolidation-eval-baseline.md))
asked of `find`, `find --consolidate` and `compose --about`, on a fresh scratch
instance of the 63-document corpus (entity extractor v4, claims, claim links,
`ctxt entity merge --auto --semantic --yes`: 24 merges), 40 requests under
each instance language (`en`, `fr`, set by `-instance-config language={lang}`),
deterministic lines and the judge (main `nvidia/nemotron-3.5-super-vl:free`,
second `nvidia/nemotron-3-ultra-550b-a55b:free`; 239 of 240 graded by the main,
agreement with the second on pass/fail 220 of 233). Writer:
`qwen3:4b-instruct-2507-q4_K_M` through the tunnel. The bar is `DefaultBar`.
`compose` takes no structure: the rules choose.

## 4-billion-parameter writer, 80 runs per surface

| line (bar) | find | consolidate | compose |
|---|---|---|---|
| item recall (0.80) | 0.96 | 0.90 | 0.86 |
| recall, English / French items (0.75) | 0.96 / 0.94 | 0.91 / 0.88 | 0.85 / 0.85 |
| document precision (0.80) | 0.48 | 0.73 | 0.81 |
| contradictions surfaced (0.80) | 0.00 | 0.56 | 0.57 |
| updates surfaced (0.80) | 0.00 | 0.67 | 0.78 |
| answer in instance language (0.95) | 0.00 | 0.06 | 0.95 |
| statements credited (0.90) | 0.00 | 0.00 | 0.93 |
| items quoted and attributed (0.80) | 0.00 | 0.89 | 0.85 |
| structure fit, judge >= 4 (0.80) | 0.00 | 0.00 | 0.18 |
| fat topics, both languages (0.90) | 1.00 | 0.93 | 0.96 |

Compose per intent (n, recall, precision, relations surfaced, language,
credit, structure fit): fact 16, 0.81, 0.94, 0.38, 0.75, 0.88, 0.38; overview
16, 0.91, 0.78, 0.78, 1.00, 1.00, 0.20; timeline 12, 0.81, 0.77, 0.50, 1.00,
0.92, 0.08; comparison 12, 0.87, 0.70, 0.83, 1.00, 0.83, 0.00; changed 12,
0.91, 0.65, 0.75, 1.00, 0.92, 0.00; open 12, 0.83, 0.96, 0.73, 1.00, 1.00,
0.33. The second judge passes 27 of 77 compose responses (0.35); the main 14
of 79.

Time per compose request: mean 25.6 s (en) and 28.6 s (fr), longest 73 s; a
fact lookup 2 to 12 s, a fat-topic brief 30 to 70 s. Cost 0 (local).

## What the numbers say

- Passes: recall (0.86, 0.04 under consolidate), language (0.95 on the line;
  every undetected run is an answer of one short sentence), statements
  credited (0.93), items quoted and attributed, document precision, fat
  topics.
- Fails: contradictions surfaced (0.57), updates surfaced (0.78), structure fit
  (0.18; per intent 0.00 to 0.38, every intent under 0.60).
- Contradictions track the claim linker, not the writer: consolidate gets 0.56
  from the same links, and a stored thread is always printed whole. `conflicts`
  also asks the writer for disagreements the links missed, which is where its
  requests gain (open: 0.73 surfaced).
- Structure fit is the writer and the form. The judge's reasons on three
  responses: the answer carries a caveat and a thread about something else
  (a link the linker got wrong), then "Other passages" that "resemble a bare
  document list"; the brief groups by entity tag, not by the facets asked,
  with repeated facts; the comparison alternates the two subjects instead of
  aligning them and has no "what differs". The appendix that buys recall costs
  form: without it (`Other passages` stripped from the same responses and
  rescored) recall is 0.78 and contradictions 0.41, updates 0.53, credited
  0.96, precision 0.81.

## Larger writer

`qwen3.8:27b-q4_K_M` on six requests under the English instance (fact q01 and
q04, overview q09, timeline q17, comparison q23, open q35; `knowledge.compose.call_timeout`
20 minutes), judged by both models, against the 4-billion-parameter run on the
same six:

| request | 27B recall | 27B judge (main / second) | time | 4B recall | 4B judge | time |
|---|---|---|---|---|---|---|
| q01 fact | 1.00 | 3 / 2 | 208 s | 1.00 | 2 / 5 | 6 s |
| q04 fact | 0.33 | 3 / 5 | 172 s | 0.67 | 4 / 5 | 6 s |
| q09 overview | 1.00 | 3 / 2 | 548 s | 1.00 | 2 / 2 | 25 s |
| q17 timeline | 0.67 | 2 / 2 | 330 s | 0.67 | 1 / 2 | 8 s |
| q23 comparison | 1.00 | 2 / 2 | 1002 s | 1.00 | 2 / 5 | 41 s |
| q35 open | failed | 1 / 1 | 607 s | 0.50 | 2 / 2 | 16 s |

The larger writer does not move structure fit (main judge 2 to 3 on five
graded responses, 4B 1 to 4): the failure is the form, not the sentences. It
costs 20 to 45 times the time, and the open request hit the Ollama client's
ten-minute limit with no writer answer. A 12-request, both-language run of the larger
writer was stopped at the first fat topic (more than ten minutes for one
brief); the six above are what was measured.

## Reproduce

[Compose runbook](../operations/runbooks/compose.md), "Measuring it". The
scratch instance was ingested once and asked by every run
(`-skip-ingest -instance-label`). Ingest of the corpus took 24 minutes.
