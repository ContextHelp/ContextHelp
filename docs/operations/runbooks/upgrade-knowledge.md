# Upgrade a live instance to the consolidated-knowledge release

This release adds the document language, entity names per language,
quoted claims, claim links across objects and languages, and the semantic
entity merge. Documents stored by an earlier release gain all of it by
being re-derived from their stored content. This runbook is the order to
do it in on an instance that holds data you care about: copy first, count,
apply by language, run the merge pass, read the review queue.

Nothing here touches an original. Raw content, ids, ownership and
captured sources stay as stored; only derived data (summaries, tags,
graph, mentions, claims) is rewritten, and entity merges are redirects an
operator can undo.

## What runs by itself, and what you decide

| Step | Who | Bucket (ADR-070) |
|---|---|---|
| Tables `entity_labels`, `claim_index`, the merge queue, and their backfill | The first start of the new binary | `reindex_auto`: nothing to do |
| `doc_language`, `entity_extractor` (versions 3 and 4), `claim_extractor` re-derive | The daemon at its next start, for pipelines whose models are local | `reingest_selective` |
| Claim links of each re-derived object | The daemon queues a `claim_link` job per object that holds claims; `ctxt upgrade rederive` links in the command | none: a job, not a step |
| Entity merge pass | Once, after the batch | none: a job, not a step |
| Pipelines with a hosted model | Deferred, listed by `ctxt upgrade status`; they run only with `--budget` | |

If you do nothing, the daemon does the whole path at its next start with
local models, at its own pace (`upgrade.rederive.pause`, default 2 s
between objects). Use this runbook to choose the order, see the cost
first, or do it under supervision. To keep the daemon from starting before
you are ready, set `upgrade.rederive.enabled: false` before the first
start of the new binary.

## Before you start

- A local language model and the default embedding model, both at a
  loopback or private address. Without a language model nothing is
  extracted; without an embedding model the claim linker and the
  semantic merge find less (name matches only).
- Room for a copy of the data directory.
- Time, measured on ten French and English documents of about 3,000
  characters with a 4-billion-parameter local model: about a minute per
  document through `ctxt upgrade rederive` (one at a time: extraction,
  claim links, a merge pass per run), about 30 seconds through the
  daemon with two workers. Plan `N` documents as `N` minutes through the
  command, and run it by language so the first results come early.

## 1. Copy

1. Stop the daemon of the instance.
2. Copy the data directory (the database, its `-wal` and `-shm` if
   present, and the blob directory) to a scratch directory.
3. Point a config at the copy (`storage.data_dir`) and at the models you
   will use, and add `upgrade.rederive.enabled: false` so a daemon started
   on the copy does not re-derive by itself.
4. Migrate the copy with the new binary: start `dpkms serve --config
   scratch.yaml --port 18741` (any free port) until it is ready, then stop
   it. The re-derive commands open the database directly, read-only for
   `--dry-run`, and a read-only open refuses a database older than the
   binary ("schema version does not match"); only the daemon migrates it.

`ctxt upgrade rederive` runs on the copy with the daemon stopped: it opens
the database directly and takes its lock, a running daemon refuses it at
once, and `--server` is refused. The commands that only read the result
(`ctxt claim`, `ctxt entity candidates`, `ctxt upgrade status`) talk to a
daemon: start the scratch one again, after the run, and pass `--server
http://127.0.0.1:18741`.

## 2. Count (dry run)

```bash
ctxt --config scratch.yaml upgrade rederive --dry-run
ctxt --config scratch.yaml upgrade rederive --dry-run --format json
```

Nothing is written and no model is called. The plan has the counts of
[the language backfill](document-language-backfill.md) (stale objects, by
language, by changed step, deferred groups with their reason) and a block
for the knowledge steps:

| Line | Meaning |
|---|---|
| objects that gain claims | Selected stale objects whose pipeline runs `claim_extractor`: exact, they are what the run will re-derive |
| up to N model calls | Windows of claim extraction plus one entity call per object: an upper bound, on top of the calls the rest of the pipeline already makes |
| objects holding claims not yet linked | The backlog of an earlier run: exact |
| claim links: at most P pairs in at most C calls | `max_pairs` and `max_calls` (`knowledge.claims.link`) times the objects to link: an upper bound, since the claims are not known before the re-derive |
| entities, with no name from a document yet | Entities that carry only a title, alias or slug label; the re-derive names them |
| entity merge now | The merge pass planned over the entities as they are now (pairs, labels to embed, model calls); it is planned again after the re-derive, over more labels |

A group whose models are hosted is listed under `deferred` with the
reason and is not counted as work.

## 3. Apply to the copy, by language

Start with a language that is not English: English documents lose nothing
by waiting, since the prompts already produced English.

```bash
ctxt --config scratch.yaml upgrade rederive --language fr --yes
```

Per object, in this order: re-derive from stored content, stamp the
object current, link its claims. The command reports what it did:

```
Re-derive done: 6 re-derived, 0 stamped, 0 left (language), 0 skipped, 0 failed, 0 retry later, cost 0.0000 USD.
Claims: 6 objects hold claims; 6 linked now (0 from earlier runs), 0 queued for the daemon, 0 failed.
Entity merge: 3 merged, 9 waiting in the review queue, 1 ruled out, 8 model calls.
Entities no document mentions any more: 4 (left in their old namespace, never merged across namespaces):
  org/paris (now place/paris)
```

Run it again for the other languages, or without `--language` for the
rest. Each run links the objects the previous one left unlinked, and runs
the merge pass once when it finishes the batch (a run that stops early,
for a budget or an interruption, does not run it; the run that finishes
does).

Check the copy with a scratch daemon on it (see step 1): `ctxt claim list
--object <id>`, `ctxt claim links <id>`, `ctxt entity labels <slug>`, and
that `ctxt show <id>` shows the same raw content as the live instance.

## 4. Read the merge results

```bash
ctxt --server http://127.0.0.1:18741 entity candidates --status pending   # the review queue
ctxt --server http://127.0.0.1:18741 entity candidates --status merged
```

The pass merges a pair only when a vector or name match, a corroborating
signal and a model's verdict `same` all agree; everything else waits in
the review queue with its scores and reason. Decide the pairs you can
(`ctxt entity merge <a> <b> --yes`, `ctxt entity distinct <a> <b> --yes`);
see [entity labels and merge](entity-labels-and-merge.md). A merge is a
redirect: `ctxt entity unmerge <loser> --yes` undoes it.

### Entities of the previous release

`entity_extractor` version 4 files places, events and works under new
namespaces. The entities an older version made (`org/paris`,
`concept/seine`) are not renamed and not merged into the new ones
(`place/paris`): the namespace gate is a hard rule of the merge, and a
company called Orange and a fruit called orange must never meet. After a
re-derive the old entity is a row no re-derived object mentions. The
command reports each one, with the entities of other namespaces that carry
the same name (`org/paris (now place/paris)`), and `ctxt upgrade status`
shows their count. What you do with them:

- Nothing: they cost a row each and appear in `ctxt entity list` under
  the old namespace.
- Look at them: `ctxt entity list --namespace concept` shows what is left
  under an old namespace, `ctxt entity backlinks <slug>` shows that no
  object mentions it. There is no command that deletes an entity; one
  with no mention changes no answer.

An entity an object you did not re-derive (a language you left for later,
a hosted group) still mentions is not reported: it is not stale yet.

## 5. Apply to the instance

When the copy looks right:

1. Stop the daemon (or keep it stopped).
2. Run the same commands without `--config scratch.yaml`, by language.
3. Start the daemon. It finds nothing stale and schedules nothing. The
   claim links of objects the command could not link (no local model at
   the time) are picked up by the next `ctxt upgrade rederive --yes`. The
   command's own report is printed when it ends; `ctxt upgrade status`
   shows what the daemon runs, not a command in another process.

Or let the daemon do it: start it with `upgrade.rederive.enabled: true`
(the default). It re-derives the local pipelines, the service queues one
`claim_link` job per object, and the merge pass runs when the batch ends.
`ctxt upgrade status` shows the progress, the claim-link jobs and the
merge pass, after the run too, until the daemon restarts:

```
Upgrade state: idle
  Claim links: 6 linked, 0 queued for the daemon, 0 pending, 0 failed
  Entity merge: 3 merged, 9 in the review queue, 1 ruled out, 8 model calls
  Entities no document mentions any more: 4 (old namespace; never merged across namespaces)
```

## 6. Hosted models

A pipeline whose language model or embedding model is hosted is deferred:
its objects stay as stored, and `ctxt upgrade status` lists them with the
reason. `--budget <usd>` lets such a group run and stops at the ceiling
(`ctxt upgrade rederive --budget 5 --yes`). The claim linker and the
entity merge pass never ask a hosted model, with or without a budget: a
pair that needs one stays pending, and the report says why.

## If it goes wrong

| Symptom | What to do |
|---|---|
| The command refuses at once (exit 1, "locked") | The daemon runs on this data directory: stop it |
| `claim links: no local model` in the notes | The language or embedding model is missing, hosted, or down. The objects are re-derived and current; run `ctxt upgrade rederive --yes` again once the model is back: it links the objects left unlinked |
| The run stopped (budget, Ctrl-C, outage) | Run the same command again. A re-derived object is stamped current and leaves the stale set; an unlinked one is linked; the merge pass runs when the batch ends |
| `Failed` objects | One call failed for them; they stay stale and are tried again, three strikes make a durable skip, shown by reason in `ctxt upgrade status` |
| A merge you disagree with | `ctxt entity unmerge <loser> --yes`; the pair is ruled out for good |
| Too many pairs in the review queue | `ctxt entity candidates --status pending --format json`, sort by cosine; lower `knowledge.entities.merge.auto_threshold` toward 0.85 for more automatic merges (see [entity labels and merge](entity-labels-and-merge.md)) |

## Related

- [Backfill derived data to follow the document language](document-language-backfill.md): flags, exit codes, resume
- [Entity labels and merge](entity-labels-and-merge.md): labels, the merge pass, the review queue, undo
- [Claims](claims.md): claim nodes, links, the linker's bounds
- [Consolidate](consolidate.md): the knowledge set built from them
