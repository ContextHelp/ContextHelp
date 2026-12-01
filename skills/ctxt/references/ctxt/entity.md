# `ctxt entity`

List, inspect, search, trace backlinks, read the per-language labels of, and merge canonical `@namespace.slug` entities.

- **Use `entity`** for canonical IDs, aliases, and backlinks.
- **Use `resolve @<slug>`** for pipe-friendly entity body + provenance ([resolve.md](resolve.md)) or `page` for synthesized wiki pages ([page.md](page.md)).

## Execution Profile

- **Side effect**: `read` (`list`, `show`, `search`, `backlinks`, `labels`, `candidates`); `write` (`merge`, `unmerge`, `distinct`: need `admin:entities`, `--yes` to apply, `--dry-run` to preview)
- **Idempotency**: `yes` for the reads; `conditional` for `merge` and `unmerge`

## Subcommands & Flags

```bash
ctxt entity list [--namespace <ns>] [--limit <n>]
ctxt entity show <slug>
ctxt entity search <query>
ctxt entity backlinks <slug>
ctxt entity labels <slug>
ctxt entity candidates [--namespace <ns>] [--status pending|merged|distinct|all]
ctxt entity merge <a> <b> [--dry-run] [--yes]   # a becomes a redirect to b
ctxt entity merge --auto [--semantic] [--namespace <ns>] [--dry-run] [--yes]
ctxt entity distinct <a> <b> [--dry-run] [--yes]  # rule a pair out for good
ctxt entity unmerge <slug> [--dry-run] [--yes]
```

| Flag | Subcommand | Default | Purpose |
|---|---|---|---|
| `--limit <n>` | `list` | `50` | Maximum results |
| `--namespace <ns>` | `list`, `candidates`, `merge --auto` | `""` | Filter by namespace (e.g. `project`, `stripe`) |
| `--auto` | `merge` | off | Merge every pair `candidates` lists instead of one named pair |
| `--semantic` | `merge --auto` | off | Also run the semantic stages: names that differ across languages, found by name and label vector, corroborated, confirmed by a local model; the rest waits in `candidates --status pending` |
| `--status` | `candidates` | `""` | List the semantic review queue (`pending`, `merged`, `distinct`, `all`) instead of the key matches |
| `--yes` | `merge`, `unmerge`, `distinct` | off | Apply (required unless `--dry-run`) |

## Agent Recipes

```bash
ctxt entity list --namespace project --limit 50 --format json
ctxt entity show stripe.api --format json
ctxt entity backlinks stripe.api --format json
ctxt entity search "payment" --format json
ctxt entity labels concept/germany --format json
ctxt entity candidates --namespace concept --format json
ctxt entity merge concept/allemagne concept/germany --dry-run
ctxt entity merge concept/allemagne concept/germany --yes
ctxt entity merge --auto --semantic --dry-run
ctxt entity candidates --status pending --format json
ctxt entity distinct concept/georgie concept/georgia --yes
ctxt entity unmerge concept/allemagne --yes
```

Merging redirects, never rewrites: the loser keeps its row, slug and edges, and its labels show on the winner. Entities in different namespaces never merge (exit 4); `unmerge` undoes a merge and the pair is not joined again. `merge --auto --semantic --dry-run` plans the semantic stages and calls no model. A hosted model is never asked: without a local one the pairs wait. Exit 2 without `--yes`, 3 unknown entity, 5 token lacks `admin:entities`.

## Next Steps

- Resolve entity body + provenance: [resolve.md](resolve.md) · Filter objects by mention: [list.md](list.md) · Synthesized page: [page.md](page.md)
