# Entity labels and merge

One thing is often named in more than one language: a French document says
"Allemagne", an English one "Germany". Each document's mention makes an
entity of its own, so one country is two entities. This runbook is how the
instance records the names an entity goes by, joins the entities that
carry the same name, and how to undo a join.

Nothing here rewrites a slug, an edge or a stored document. A join is a
redirect: the entity that was joined keeps its row, its slug and every
edge that names it.

## What is stored

| Thing | Where | Meaning |
|---|---|---|
| Label | `entity_labels` | One name of one entity in one language: the text as written, its match key, `pref`, `alt` or `former`, and the object whose text carried it (none for a title or alias of the entity record) |
| Match key (`norm`) | `entity_labels.norm` | The text with NFKC applied, case, accents and punctuation folded, whitespace collapsed; Arabic marks, tatweel and alef variants folded. "Université" and "universite" have one key |
| Document language | `metadata.doc_language` | Written by the `doc_language` step: the detected language, absent when unknown. Not `metadata.language`, which names a programming language |
| Redirect | `entities.merged_into`, `merge_method` | The entity this one was joined into, and how: `exact`, `fold` or `manual` |
| Split | `entities.metadata.distinct_from` | The entities an operator split this one from; the automatic merge never joins the pair again |

A label's language is the language of the passage the name stood in
(`und` when no language can be told, `mul` for a person's name). Titles,
aliases and slugs of entities stored before labels existed were labelled
`und` by the upgrade (`reindex_auto`: from stored data, no model, nothing
to run).

## What the pipeline does

- `doc_language` runs before `entity_extractor` and stores the document's
  language. It reads no model.
- `entity_extractor` (version 4) asks the model for `{ns, name, type}`
  items, the name exactly as written. The step derives the slug
  (`<ns>/<name folded and dashed>`) and records the name and the language
  of its passage on the mention's graph node. An older reply of whole
  `@namespace.slug` tokens still reads; it records no name.
- The namespace is one of `person`, `org`, `place`, `event`, `work`,
  `product`, `project`, `concept`. The prompt defines each. Then the step
  settles the confusions a small model repeats from the type the model
  gave, in English and French: a city, river, country or building is a
  `place`; a war, ceremony or competition an `event`; a document, law or
  book a `work`; a company, agency or university an `org`. The name is
  never looked at, so a company and a fruit both called Orange keep
  `org/orange` and `concept/orange`. A date, a year, a century or an
  amount is no entity and is dropped. One malformed item in the model's
  list is dropped alone; the rest of the list stands.
- When the object is written, each recorded name becomes a label of its
  entity, and the entities of that namespace that now share a match key
  are joined: the oldest entity wins, the others redirect to it.
- Readers follow the redirect. `ctxt resolve` and the entity resolve
  answer with the entity a redirect points to, and the labels of what was
  joined show on the winner.

The namespace is a hard gate: `org/orange` (the company) and
`concept/orange` (the fruit) never join, however alike their names.

A join by key is not a judgement that two things are the same, so the
join has a homonym guard. Two entities of one namespace that share a key
are held back, not joined, when what else is known says they are two
things that share a name:

- each carries external identifiers (`metadata.same_as`, the registry
  URL) and they share none;
- one is named with a disambiguating qualifier (a label written `Paris,
  Texas` or `Mercury (planet)`) and the other is not, or both are and the
  qualifiers differ.

A held pair is not lost: the semantic merge (below) picks it up, asks the
model about it and either merges it, leaves it in the review queue or
rules it out.

## Names that differ: the semantic merge

Allemagne and Germany, Londres and London, Mohamed and Muhammad do not
share a key. The semantic merge finds such pairs, checks them and merges
the ones that pass every gate. A model can confirm a pair the stages
found; it never invents one.

| Stage | Rule |
|---|---|
| Candidates | Two canonical entities of one namespace (never across namespaces) whose names look alike: a shared key the homonym guard held back; the same consonant skeleton word for word (`mohamed`, `muhammad`); a Jaro-Winkler score of the two keys at or above `jaro_winkler` (0.92); or the cosine of the label vectors at or above `review_threshold` (0.80). A pair an operator ruled out (`distinct_from`) is never proposed |
| Label vectors | Each label is embedded as `<label> (<namespace>): <first sentence of an object that carries it>`, so Mercure the god, the planet and the element embed apart. The default embedding model embeds them; the vectors are kept per model and are rebuilt from stored data |
| Corroboration | Independent signals, each counted once: a third entity named beside both; a shared external ID; a shared date or number in the passages that carry the names; an object of one session or thread that carries both |
| Verdict | The pairs that could merge go to the local language model, up to `batch` (8) pairs per call, with both names, their languages and two short passages each. It answers `same`, `different` or `unsure` |
| Decision | Merge only when: (cosine at or above `auto_threshold` (0.90) OR a name match) AND at least one corroboration signal AND the verdict is `same`. Two signals when the namespace is `person` and the two were named in no language in common. `different` rules the pair out for good. Anything else waits in the review queue |

The thresholds are starting values (`knowledge.entities.merge`, see
[configuration](../../ctxt/configuration.md)). They are measured on the
fixtures in `internal/entitymerge/testdata/entity_pairs.json` (18 pairs
that are the same thing in French and English, 14 hard negatives: two
places named Paris, a French Géorgie that is a US state, Mercure the god
and Mercury the planet, two painters, two boxers) with
`snowflake-arctic-embed2` and `qwen3:4b-instruct-2507-q4_K_M` through a
local Ollama (`CTXT_EVAL_OLLAMA=<endpoint> go test -run Live -v
./internal/entitymerge`):

| Measure | Result |
|---|---|
| Cosine of the true pairs | 0.66 to 0.91, median 0.89 |
| Cosine of the hard negatives | 0.29 to 0.76, median 0.51 |
| Auto 0.90, review 0.80 (the defaults) | 11 merges, all right (precision 1.00), recall 0.61 |
| Auto 0.85, review 0.75 | 13 merges, all right, recall 0.72 |
| Auto 0.80, review 0.75 | 14 merges, all right, recall 0.78 |

The cosine only gates: no pair merged on it alone, and the model's
verdict, the corroboration signal and the namespace never let a hard
negative through at any of these settings. The recall left is the model
and the rules: a 4B model called Vienna and Vienne different (a verdict
`different` closes the pair; an operator overrules it with `ctxt entity
merge`), a cross-language person with one signal waits for a second, and a
pair with no signal waits. Lower `auto_threshold` toward 0.85 for more
recall; the defaults favour precision. The shipped values are pinned after
the consolidation corpus run.

```bash
ctxt entity merge --auto --semantic --dry-run   # the plan: no model is called, nothing is written
ctxt entity merge --auto --semantic --yes       # merge, rule out, queue
ctxt entity candidates --status pending         # the review queue, with scores, signals and reasons
ctxt entity merge concept/londres concept/london --yes     # your decision: merge
ctxt entity distinct concept/georgie concept/georgia --yes  # your decision: different things
```

`--dry-run` embeds nothing and asks no model: it counts the label
descriptions that have no cached vector and the model calls the run would
make, and lists the pairs the name matches and the cached vectors give.
A run reports the pairs it merged, queued and ruled out.

The models are the instance's own and must be local: the default
embedding model and the LLM provider, each at a loopback or private
address. A hosted model is never asked; the pairs that need it stay
pending and the report says why (`ctxt entity merge --auto --semantic`
prints the notes). With no embedding model only name matches are found,
with no language model nothing merges.

A merge made this way is recorded with the method `semantic`. It is
reversible like every merge: `ctxt entity unmerge <loser> --yes` undoes it
and rules the pair out.

## Inspect

```bash
ctxt entity labels concept/germany          # every name, per language
ctxt entity candidates                      # pairs the keys call for
ctxt entity candidates --namespace concept --format json
ctxt entity candidates --status pending     # the semantic merge's review queue
```

`labels` lists a joined entity's labels too; the Owner column names the row
each belongs to. A reader sees a label only when it can read the object
that carried it.

## Join and undo

```bash
ctxt entity merge concept/allemagne concept/germany --dry-run
ctxt entity merge concept/allemagne concept/germany --yes
ctxt entity merge --auto --dry-run          # every pair `candidates` lists
ctxt entity merge --auto --namespace concept --yes
ctxt entity unmerge concept/allemagne --yes
```

`merge <a> <b>` makes `<a>` a redirect to `<b>`; the commands need the
`admin:entities` scope (the `admin` role). They apply only with `--yes`.
`ctxt entity distinct <a> <b> --yes` records two entities as different
things: the pair leaves the review queue and no merge proposes it again.
Exit codes: 2 without `--yes`, 3 an unknown entity, 4 a refused merge
(another namespace, `<b>` itself joined, `<a>` already joined) or an
entity that is not joined, 5 a token without the scope.

`unmerge` clears the redirect, takes the labels of `<a>` off the winner
and drops the aliases only `<a>` carried. Whatever had been joined into
`<a>` before is joined into it again. The pair is remembered as split:
a later mention of the same name does not join it again. A registry sync
that rewrites the entity's metadata forgets the split.

## Upgrade

| Change | Bucket | What runs |
|---|---|---|
| `entity_labels` table, merge columns, label backfill | `reindex_auto` | At the first start: the migration labels every stored entity from its title, aliases and slug. Nothing to do |
| `doc_language` step, `entity_extractor` versions 3 and 4 | `reingest_selective` | The daemon re-derives the objects of the pipelines that run them (nothing is fetched) under the usual locality rules: a pipeline with a hosted model waits for `--budget`. `ctxt upgrade rederive --dry-run` counts them. Until an object is re-derived it has no recorded names, so only its title and aliases (labelled `und`) take part in a join. Version 4 files places, events and works under new namespaces; the entities an older version made (`org/paris`) stay as they are and do not join the new ones (`place/paris`) |

`ctxt upgrade rederive --yes` runs the semantic merge pass itself, once,
when it has finished its batch, and `ctxt upgrade status` shows its result;
the daemon's automatic re-derive does the same. Run `ctxt entity merge
--auto --dry-run` to see what is left, read the review queue
(`ctxt entity candidates --status pending`), then apply or rule out
pairs. The whole path, copy first, is in [the upgrade
runbook](upgrade-knowledge.md).

**Entities of an older version.** They are reported, not reconciled. A
merge never crosses a namespace (that gate keeps a company and a fruit
called Orange apart), so `org/paris` cannot join `place/paris`, and a
re-derive does not override the gate. After a re-derive `ctxt upgrade
rederive` lists each old entity no object mentions any more, with the
entities of other namespaces that carry the same name, and `ctxt upgrade
status` counts them. An entity an object you have not re-derived still
mentions is not listed: it is not stale yet.

## Limits

- On 65 French and English Wikipedia excerpts and handwritten notes,
  `entity_extractor` version 4 with a 4B local model keeps 91% of the
  names that appear in several documents in one namespace (version 3: 75%)
  and puts 3% of the slugs under `concept` (version 3: 41%). What is left
  is real ambiguity or a model slip: Notre-Dame de Paris is a `place`
  as the cathedral and a `work` as the novel; a chemical element is a
  `concept` in one text and a `product` in another; a country is sometimes
  an `org` when the text speaks of its government. The namespace is a hard
  gate, so those pairs never merge; `ctxt entity merge a b` joins two
  entities of one namespace by hand and does not cross it.
- Entities made before version 4 stay in the namespaces they were given
  (`org/paris`, `concept/seine`) and do not join the new ones
  (`place/paris`). A re-derived object mentions the new entity; the old
  entity stays as a row that no re-derived object mentions.
- Labels and joins follow the names the model wrote; a model that
  returns a name in a language other than the passage's gives a label in
  the passage's language.
- A mention joins an entity on equal keys only, at ingest. Names that differ
  beyond case, accents and punctuation (Allemagne and Germany) join when
  the semantic merge runs, or by hand with `ctxt entity merge`.
- The semantic merge is run by the operator (`ctxt entity merge --auto
  --semantic`); the daemon does not schedule it. It compares every pair of
  canonical entities of a namespace, so on a very large namespace run it
  per `--namespace` and expect the first run to embed every label.
- A label description is embedded with the first sentence of one object
  that carries the name; an encrypted object gives none.
- The homonym guard reads labels and external IDs. Two entities that
  share a bare name and carry neither qualifier nor external ID are
  joined at ingest as before; the model's verdict cannot reach a pair
  that was already joined: `unmerge` it.
- A label of an object that is deleted stays until the entity is deleted;
  readers who cannot read the object never see it.
