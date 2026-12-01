# Claims

A claim is one statement an object makes, kept with the exact passage of
the object's text that states it. A document's claims can always be traced
back to where they were written, in the language they were written in.
This runbook is what the instance stores, when claims are made, what caps
them, and how to look at them and re-make them.

## What is stored

| Thing | Where | Meaning |
|---|---|---|
| Claim | a `claim` node in the object's graph (`<object>/claim/<n>`) | `label`: the statement in the language of its passage, never translated. `content`: the quote, copied from the object's text. Metadata: `quote_start`, `quote_end` (character offsets in `raw_content`, end exclusive), `lang`, `kind`, `as_of` and `as_of_basis`, `stable_key` |
| Entities | `references` edges from the claim node | The entities the claim is about, only entities the object already mentions |
| Index | `claim_index` table | Claim ID, object, entity, language, date and the hash of the quote. No claim text |
| Truncation | `metadata.claims_truncated`, `metadata.claims_capped_by` | Set when a cap left part of the text without claims |
| Links | `edges` table, `from_type` and `to_type` `claim` | Typed links between two claims: `duplicates`, `complements`, `supersedes`, `contradicts` (and the inverses `superseded-by`, `contradicted-by`), with provenance in the edge metadata. See "Links between claims" |
| Link cut | `metadata.link_truncated`, `metadata.link_pairs_left` | Set when a bound left candidate pairs of the object unjudged |

The quote is the only copy of the passage besides the object itself, and it
lives only in the object's graph. The object's own visibility, deletion and
encryption at rest apply to it: a claim is visible only with its object,
deleting the object deletes its claims and their index rows, and the index
holds nothing a reader could read the statement from.

## How claims are made

`claim_extractor` runs in `text.short` and `text.long` after entity
resolution, only when an LLM provider is configured (without one it does
nothing, like the other model steps). It reads the whole of the object's
text, not its head:

1. The text is cut into windows of about 3000 characters, at a heading, a
   blank line, a line break or a sentence end where it can.
2. Each window goes to the model once, with the language of the window
   named, and returns statements with the passage that states each. A
   statement written in another language than its window (a model that
   translated it) keeps the passage as its text instead.
3. Code finds the passage in the window, character for character (a line
   break the model wrote as a space is allowed; nothing else). A statement
   whose passage is not in the window is a paraphrase and is dropped. The
   offsets are computed from where the passage was found; the model never
   supplies them.
4. A passage shorter than 12 characters, a statement with no text, and a
   statement already kept (same quote) are dropped.

Per object it reads at most 8 windows (about 24,000 characters) and keeps at
most 40 claims. When a cap cuts it short the object records
`claims_truncated: true` and which cap in `claims_capped_by` (`windows` or
`claims`); the rest of that object is searchable as before, it only has no
claims. A window the model cannot answer is lost, not the object; after two
windows in a row fail the step stops and keeps what it has.

The date a statement holds (`as_of`) is the date the model read in the
passage, accepted only when its year is written in the window
(`explicit`); else the object's own date (`object`); else the time the
object was captured (`capture`).

## Look

```bash
ctxt claim list --object <id>                  # the claims of one object
ctxt claim list --entity concept/allemagne     # what is said about an entity
ctxt claim list --lang fr --kind decision
ctxt claim show <id>/claim/0                   # quote, offsets, date, entities
```

`ctxt claim show` prints `source_verified`: true when the quote is the text
of the object between the stored offsets. Anything else is a defect to
report.

Check one object by hand: `ctxt show <id> --format json`, read `raw_content`
and cut it between `quote_start` and `quote_end` (characters, not bytes).

## Links between claims

A background job relates the claims of an object to claims of other
objects, in any language, with a local model (ADR-087). It is a task job
(`claim:link`), queued when an object's pipeline completes and holds
claims, or when it is re-derived; it runs in the daemon next to the other
jobs, and resumes after a restart.

For each claim of the object:

1. **Candidates**: claims of other objects that share a canonical entity
   with it. An entity merged into another (`Allemagne` into `Germany`)
   counts as that other entity, so a French and an English claim about
   the same place meet. At most 200 candidates are read, newest objects
   first.
2. **Rank and filter**: the propositions are embedded with the default
   embedding model, the candidates ranked by cosine, the top 8 kept, and
   those below the prefilter cosine (0.5) dropped. With
   `knowledge.claims.link.cross_language_only: true` only pairs whose two
   claims are known to be in different languages stay.
3. **Judge**: the pairs go to the local language model in batches of 8,
   which answers `duplicates`, `complements`, `supersedes`, `contradicts`
   or `unrelated` for each, with a confidence and a one-sentence reason.
   A pair is judged once: a link, or an `unrelated` marker edge (type
   `judged`, never shown as a link), is stored as soon as its batch is
   answered, so a pair already judged, by this object or by the other, is
   not judged again.

Two rules are code, not the model:

| Rule | Effect |
|---|---|
| Order | `supersedes` needs both claims' `as_of` known and strictly ordered (one span ends before the other begins; `2019` and `2023` order, `2023` and `2023-06` do not), and neither date may be a capture date (`as_of_basis: capture` is the day the system saw the statement, not the day it held, so it orders nothing and is not shown to the model). The newer claim is the edge's `from`. Otherwise the pair is stored as `contradicts` with `order_unknown: true`: the system never decides which side is true |
| Figures | The figures of the two quotes are read in French and English notation (`1 889`, `1,889`, `324,5`). When each quote holds a figure the other lacks, the pair is flagged `number_mismatch: true`, the model is told, and a `duplicates` verdict becomes `contradicts` (the model's word stays in `model_verdict`) |

Edge metadata: `detected_by` (`claim_linker@1`), `model`, `confidence`,
`detected_at`, `reason`, `langs` and `objects` (the two ends, in edge
order), `stable_keys`, `judged_for` (the object whose arrival judged the
pair), and the flags above. `duplicates` and `complements` are one edge
from the lexically smaller claim ID; `supersedes` and `contradicts` also
store the inverse (`superseded-by`, `contradicted-by`).

**Bounds.** Per object: 120 pairs and 12 model calls
(`knowledge.claims.link.max_pairs`, `max_calls`; one call carries up to
`batch` pairs, so 12 calls of 8 reach 96 pairs). Pairs beyond the bound
are not judged; the object records `link_truncated: true` and
`link_pairs_left`. A later run (the next re-derive of the object) judges the
rest, because it skips what is judged. A call that does not answer within
`call_timeout` (default 3 minutes) is cut by the clock and counts as a
call; two failed calls in a row end the run with an error and the job is
retried (up to 3 times), keeping what it judged. Ollama ignores the
reply-token cap, so the timeout is the bound.

**Re-derive.** A re-derived object has new claim nodes. The job starts by
reconciling the claim edges of the object by `stable_key` (the hash of the
normalised quote): an edge whose claim still exists is kept, one whose
claim now sits at another node ID is re-pointed, one whose claim is gone is
deleted; then new pairs are judged. Deleting an object deletes the edges of
its claims (`EdgeStore.DeleteByObject` matches the claim node IDs by their
object).

**Visibility.** A link is visible only when both claims' objects are
visible to the viewer, and its two claims are read through the viewer's
stores, so a viewer who is not shown an object's text sees no link on it.
Reads never write and never call a model.

**Local models only.** The job uses the registry's default embedding model
and the configured language model only when they run on this machine or its
private network. A hosted model is not used: the job then does nothing and
the object has no links until a local model is configured and the object
is re-derived.

```bash
ctxt claim links <object-id>                      # how its claims relate to other objects' claims
ctxt claim links <object-id>/claim/2 --type contradicts
```

## What to expect from the model

Measured on a scratch instance with `qwen3:4b-instruct-2507-q4_K_M` and
`snowflake-arctic-embed2` through a laptop tunnel: 27 links over 12
objects (French and English Wikipedia excerpts and handwritten project
notes), judged by hand. A call of 8 pairs took 6 to 8 seconds; an object
with 17 candidate pairs took 3 calls and about 20 seconds; an object with
no candidate costs nothing.

- Typed right or acceptably (a `duplicates` read as `complements` counts,
  and so does a real update reported as a conflict): 17 of 27 at the
  `min_cosine` of 0.5, 8 of 10 at 0.75 (the default).
- The model over-calls `contradicts` for two statements about different
  aspects of one subject (a cost and a length): 10 of the 12 `contradicts`
  at 0.5 were wrong, and the figure flag does not help when the figures
  are not the same measurement. Two real updates (a length of 412, later
  430) were typed `contradicts`, not `supersedes`: a conflict is reported,
  the update is not.
- Same-topic sentences embed at 0.5 to 0.9 with this model, so a 0.5
  prefilter admits unrelated pairs. The default `knowledge.claims.link.min_cosine`
  is 0.75: it trades recall of weak `complements` for far fewer false
  conflicts; lower it only with a stronger link model. Read a `contradicts` as "worth a look", and check
  its two quotes with `ctxt claim show`.
- A pair under `min_cosine` is still judged when its two claims state
  different values of one measurement (money, length, area, power, percent,
  duration, or a count of the same noun) and its cosine reaches
  `knowledge.claims.link.structure_min_cosine` (0.5). On 40 expected
  FR/EN relations plus 752 unrelated same-topic pairs this found 19 of the
  27 updates and contradictions (the cosine alone, 8) for 40 unrelated
  pairs handed to the judge (a plain 0.5 cosine: 128). Dates are not
  compared: the judge calls any two different dates a conflict. The edge's
  `admitted_by` says `cosine` or `structure:<kinds>`. `quote_cosine` (off)
  also takes the cosine of the two quotes; it added 3 complements and 1
  duplicate and no conflicts on the scratch instance, for 3 more calls.
- A claim is a candidate only through an entity it references. Claims about
  a topic word (`concept/budget`) rather than the project do not meet the
  claims of the other language; entity merge (same namespace only) widens
  the bridge.

## Upgrade and re-derive

| Change | ADR-070 bucket | What happens |
|---|---|---|
| `claim_index` table (SQLite migration 073, Postgres 54) | `reindex_auto` | Created at the first start; filled from the claim nodes the stored graphs already hold (none at first). A stale or missing signature (`index_signatures`, id `claim_index`) rebuilds it at the next start |
| `claim_extractor` (new step, version 1) in `text.short` and `text.long` | `reingest_selective` | Objects analysed before have no claims. The daemon re-derives them from stored content when the pipeline calls only local models; a hosted provider is deferred and shown by `ctxt upgrade status`. `ctxt upgrade rederive --dry-run` counts them by step and language |

The claim linker adds no table, no migration and no pipeline step version:
its output is edges and the `link_truncated` flag. Objects stored before it
have no links until they are re-derived (the re-derive queues the job for
each object that holds claims); an object ingested now has its job queued
when its pipeline completes.

`ctxt upgrade rederive --yes` links the claims of each object it re-derives
in the command, with the instance's local models, and links the objects an
earlier run left unlinked; the daemon queues one job per re-derived object.
Either way the link counts show in `ctxt upgrade status`. The path for a
live instance is [the upgrade runbook](upgrade-knowledge.md).

Re-deriving an object removes its claim nodes and makes them again; the
same statements get the same `stable_key`. Nothing is fetched and the
original is never touched.

## Cost

One model call per window: at most 8 per object. With a local model a
window takes seconds; with a hosted provider it is a priced call, so the
re-derive of a large store waits for `--budget` as for other hosted steps.
The linker adds, per object, at most 12 judging calls (default) and the
embeddings of its claims and their candidates; the embeddings are not
stored, so a candidate is embedded again by each run that meets it.
The model's output is capped per call where the provider takes a cap
(OpenAI-compatible, Anthropic); Ollama takes none, so a call is bounded by
the step's four-minute timeout instead.

## When something looks wrong

| Symptom | Cause |
|---|---|
| An object has no claims | No LLM configured, the object predates the step, the text was shorter than 50 characters, or the model returned no quoted statement. `ctxt upgrade rederive --dry-run` shows what is stale |
| Fewer claims than expected from a long document | `metadata.claims_truncated` says whether a cap cut it. The caps are 8 windows and 40 claims |
| `claim list --entity X` finds nothing | A claim is about an entity only when the object mentions that entity and the model named it or the passage holds its name. Entities merged into X are not followed by `claim list`; the claim linker does follow them |
| An object has claims but no links | No other object has a claim about a shared entity (entities are the bridge: a claim about no entity has no candidates); no local language or embedding model; the model found the pairs `unrelated`; or the job has not run yet (a `claim:link` job in the jobs list) |
| `link_truncated` on an object | More than 120 pairs or 12 calls were needed. Raise `knowledge.claims.link.max_calls` and re-derive the object to judge the rest |
| A `contradicts` link says `order_unknown` | The model saw an update, but the two claims' dates do not order them (a missing date, the same date, or overlapping spans). Nothing says which is true |
| A `contradicts` link says `number_mismatch` | The two quotes state different figures; check them against the quotes with `ctxt claim show` |
| A claim list is empty for a shared viewer | A claim shows only with its object's text; a viewer who is not shown the text sees no claim, and one without the entities capability sees no entity |
