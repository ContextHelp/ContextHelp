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

## Upgrade and re-derive

| Change | ADR-070 bucket | What happens |
|---|---|---|
| `claim_index` table (SQLite migration 072, Postgres 53) | `reindex_auto` | Created at the first start; filled from the claim nodes the stored graphs already hold (none at first). A stale or missing signature (`index_signatures`, id `claim_index`) rebuilds it at the next start |
| `claim_extractor` (new step, version 1) in `text.short` and `text.long` | `reingest_selective` | Objects analysed before have no claims. The daemon re-derives them from stored content when the pipeline calls only local models; a hosted provider is deferred and shown by `ctxt upgrade status`. `ctxt upgrade rederive --dry-run` counts them by step and language |

Re-deriving an object removes its claim nodes and makes them again; the
same statements get the same `stable_key`. Nothing is fetched and the
original is never touched.

## Cost

One model call per window: at most 8 per object. With a local model a
window takes seconds; with a hosted provider it is a priced call, so the
re-derive of a large store waits for `--budget` as for other hosted steps.
The model's output is capped per call where the provider takes a cap
(OpenAI-compatible, Anthropic); Ollama takes none, so a call is bounded by
the step's four-minute timeout instead.

## When something looks wrong

| Symptom | Cause |
|---|---|
| An object has no claims | No LLM configured, the object predates the step, the text was shorter than 50 characters, or the model returned no quoted statement. `ctxt upgrade rederive --dry-run` shows what is stale |
| Fewer claims than expected from a long document | `metadata.claims_truncated` says whether a cap cut it. The caps are 8 windows and 40 claims |
| `claim list --entity X` finds nothing | A claim is about an entity only when the object mentions that entity and the model named it or the passage holds its name. Entities merged into X are not followed yet |
| A claim list is empty for a shared viewer | A claim shows only with its object's text; a viewer who is not shown the text sees no claim, and one without the entities capability sees no entity |
