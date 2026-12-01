# Backfill derived data to follow the document language

Re-derive the stored section summaries, tags and graph extraction of an
instance so they are written in the language of each document. Documents
captured before the language fix (`sectioner`, `tagger`, `graph_extractor`
at version 3) carry English derived data for non-English text.

Originals are never touched: `raw_content` and the stored text stay as
captured, ids and ownership stay as they are. Only the fields the steps own
(section summaries, tags, graph nodes) are rewritten.

For a release that also adds claims, entity names and the entity merge,
follow [upgrade a live instance to the consolidated-knowledge
release](upgrade-knowledge.md): it is this procedure plus the claim links,
the merge pass and the review queue.

## Pick a path

| Situation | Path |
|---|---|
| Local models only, nothing to choose | Start the daemon. It re-derives every stale object by itself at start (`upgrade.rederive.*`); progress in `ctxt upgrade status` |
| Choose languages, see counts first, cap cost, or hosted models | `ctxt upgrade rederive` (this runbook) |

Both stamp a re-derived object current, so they never repeat work. Set
`upgrade.rederive.enabled: false` before the first start to keep the daemon
from taking the objects before you do.

## Procedure

Do it on a copy first, then on the instance.

1. **Stop the daemon of the instance.** The command opens the database
   directly and takes its lock; a running daemon refuses it at once.
2. **Copy the instance** (database file, its `-wal` and `-shm` if present,
   and the blob directory) to a scratch data directory. Point a config at
   the copy (`storage.data_dir`) and the models you will use.
3. **Count.** Nothing is written:

   ```bash
   ctxt --config scratch.yaml upgrade rederive --dry-run
   ```

   ```
   Re-derive plan (target rederive@7b435b12b08b):
     stale documents: 5
     by language: en 2, fr 3
     by step:
       graph_extractor: en 2, fr 3
       sectioner: en 2, fr 3
       tagger: en 2, fr 3
   ```

   When the stale steps include `claim_extractor` or `entity_extractor`,
   the plan ends with a `knowledge steps` block (`links` in `--format
   json`): objects that gain claims, the claim-link backlog, entities with
   no name from a document, and the entity merge pass planned over the
   entities as they are. See [the upgrade runbook](upgrade-knowledge.md).

   `by_language` counts the stale documents by detected language
   (`unknown`: short, mixed or unsupported text). `by_step` says which
   changed step each is re-derived for. A group deferred because its models
   are hosted, unknown or unavailable is listed with its reason. `--format
   json` gives the same as `plan`.
4. **Apply to the copy**, French first:

   ```bash
   ctxt --config scratch.yaml upgrade rederive --language fr --yes
   ```

   Objects in other languages stay as stored (stale, no record) for the next
   run. Check a few French documents (`ctxt show <id>`): summaries and tags
   are French.
5. **Repeat on the instance**: stop daemon, same commands without
   `--config scratch.yaml`, start the daemon.

## Flags

| Flag | Purpose |
|---|---|
| `--dry-run` | Counts by step and language; writes nothing |
| `--yes` | Required to apply |
| `--language fr,es` | ISO 639-1 codes (`en fr es de it pt ar`) or `unknown`; other documents are left alone |
| `--rate-limit N` | At most N documents per second (default unbounded; the daemon's own pause is `upgrade.rederive.pause`) |
| `--budget USD` | Ceiling on model cost. Lets a group whose models are hosted run (deferred without it), charges each call at the catalog price and stops past the ceiling. A model with no known price, or an installed step, is refused before anything runs, as with `upgrade run --budget` |
| `--format json` | `{plan, result}` document; `result` is absent on a dry run; `plan.links` and `result.knowledge` hold the knowledge steps |

English documents need no re-derive for the language (the prompt already
produced English); leave `en` out of `--language` to skip them. They remain
stale for the daemon, which re-derives them for no change at its next start;
set `upgrade.rederive.enabled: false` to avoid that.

## After each object: claim links, merge pass, stale entities

A run that re-derives an object holding claims links them to the claims of
the other objects before it goes on (`claim_link`, the job the daemon's
workers would run; here the command runs it, with the instance's local
models). When the batch is finished it runs the entity merge pass once
(`ctxt entity merge --auto --semantic`). Both use local models only: a
model that is hosted, down or missing makes them do less and say why, and
never fails the re-derive. A later run links what an earlier one left
unlinked (an interruption, a missing model) and runs the merge pass when
it finishes a batch. They use no `--budget`: nothing here is priced.

The result lists the entities the re-derive left with no mention (the
old namespace of a name now filed under another, `org/paris` beside
`place/paris`). They are reported, never merged: the namespace gate is a
rule of the merge. See [entity labels and merge](entity-labels-and-merge.md).

## Resume and progress

A re-derived document is stamped with the current signature and leaves the
stale set, so a rerun does exactly the rest. Ctrl-C, a provider outage, a
budget stop and a crash all end the same way: run the command again.
Progress and the last result, the claim-link counts and the merge pass
show in `ctxt upgrade status` for what the daemon runs; the command prints
its own report when it ends. A document that fails a model call stays stale and
counts a try; after three strikes for the same target it is skipped for
good, and shown as a count by reason.

## Exit codes

| Code | Meaning |
|---|---|
| 0 | Done, or counts printed |
| 1 | A document failed, a group stopped on repeated failures, or the run stopped (budget, interruption) |
| 2 | Usage: `--yes` missing, unknown language, `--server` given, unpriced model under `--budget` |
| 70 | Model catalog unreachable under `--budget` |

## Known limits

- A model that answers the tagger with prose instead of a tag list leaves
  that document's tags as stored (reason `unusable_reply`). The same model
  stored no model tags for it before.
- Language is detected from stopword profiles over the head of the text
  (`en fr es de it pt ar`). Short or mixed text is `unknown`: its prompt
  has no language instruction, so re-deriving it changes nothing.
- The command reads the whole stale set once for the dry run (one text read
  per document).
