# Backfill derived data to follow the document language

Re-derive the stored section summaries, tags and graph extraction of an
instance so they are written in the language of each document. Documents
captured before the language fix (`sectioner`, `tagger`, `graph_extractor`
at version 3) carry English derived data for non-English text.

Originals are never touched: `raw_content` and the stored text stay as
captured, ids and ownership stay as they are. Only the fields the steps own
(section summaries, tags, graph nodes) are rewritten.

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
| `--format json` | `{plan, result}` document; `result` is absent on a dry run |

English documents need no re-derive for the language (the prompt already
produced English); leave `en` out of `--language` to skip them. They remain
stale for the daemon, which re-derives them for no change at its next start;
set `upgrade.rederive.enabled: false` to avoid that.

## Resume and progress

A re-derived document is stamped with the current signature and leaves the
stale set, so a rerun does exactly the rest. Ctrl-C, a provider outage, a
budget stop and a crash all end the same way: run the command again.
Progress and the last result show in `ctxt upgrade status` (also from
another terminal). A document that fails a model call stays stale and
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
