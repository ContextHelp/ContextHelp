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
- `entity_extractor` (version 3) asks the model for `{ns, name, type}`
  items, the name exactly as written. The step derives the slug
  (`<ns>/<name folded and dashed>`) and records the name and the language
  of its passage on the mention's graph node. An older reply of whole
  `@namespace.slug` tokens still reads; it records no name.
- When the object is written, each recorded name becomes a label of its
  entity, and the entities of that namespace that now share a match key
  are joined: the oldest entity wins, the others redirect to it.
- Readers follow the redirect. `ctxt resolve` and the entity resolve
  answer with the entity a redirect points to, and the labels of what was
  joined show on the winner.

The namespace is a hard gate: `org/orange` (the company) and
`concept/orange` (the fruit) never join, however alike their names.
A join by key is not a judgement that two things are the same: two
different things of one namespace that share a name (a Paris in France
and a Paris in Texas, both `concept`) are joined too. Check
`ctxt entity candidates` after a bulk import, and `unmerge` what is wrong.
Candidates from similar names in different languages (Allemagne,
Germany), and a model's check, are not part of this.

## Inspect

```bash
ctxt entity labels concept/germany          # every name, per language
ctxt entity candidates                      # pairs the keys call for
ctxt entity candidates --namespace concept --format json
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
| `doc_language` step, `entity_extractor` version 3 | `reingest_selective` | The daemon re-derives the objects of the pipelines that run them (nothing is fetched) under the usual locality rules: a pipeline with a hosted model waits for `--budget`. `ctxt upgrade rederive --dry-run` counts them. Until an object is re-derived it has no recorded names, so only its title and aliases (labelled `und`) take part in a join |

Run `ctxt entity merge --auto --dry-run` after the re-derive has finished,
read the pairs, then apply them with `--yes`.

## Limits

- Labels and joins follow the names the model wrote; a model that
  returns a name in a language other than the passage's gives a label in
  the passage's language.
- Equal keys only. Names that differ beyond case, accents and punctuation
  (Allemagne and Germany, Londres and London) do not join by themselves;
  join them with `ctxt entity merge`, or give the entity the second name as
  an alias (the alias is labelled and the next mention of it joins).
- A label of an object that is deleted stays until the entity is deleted;
  readers who cannot read the object never see it.
