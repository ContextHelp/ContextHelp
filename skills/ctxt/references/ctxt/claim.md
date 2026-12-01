# `ctxt claim`

List and show the claims extracted from objects: one statement each, kept with the verbatim passage that states it and where that passage sits in the object's text.

- **Use `claim`** to find what documents say, in the language they said it, with the quote to prove it. For whole objects use [list.md](list.md) or [find.md](find.md).

## Execution Profile

- **Side effect**: `read` (all subcommands)
- **Idempotency**: `yes`

## Subcommands & Flags

```bash
ctxt claim list [--object <id>] [--entity <slug>] [--lang <code>] [--kind <kind>] [--limit <n>]
ctxt claim show <object_id>/claim/<n>
```

| Flag | Subcommand | Default | Purpose |
|---|---|---|---|
| `--object <id>` | `list` | `""` | Only the claims of this object |
| `--entity <slug>` | `list` | `""` | Only claims about this entity (slug, `@ns.slug` or URI) |
| `--lang <code>` | `list` | `""` | Only claims whose passage is in this language (`fr`, `en`, ...) |
| `--kind <kind>` | `list` | `""` | `fact`, `event`, `decision`, `open_question` or `commitment` |
| `--limit <n>` | `list` | `50` | At most this many (500 max) |

## Agent Recipes

```bash
ctxt claim list --object obj_01H --format json
ctxt claim list --entity concept/allemagne --lang fr --format json
ctxt claim show obj_01H/claim/0 --format json   # quote, quote_start, quote_end, source_verified
```

A claim's `quote` is copied from the object's text and `quote_start`/`quote_end` are character offsets into `raw_content`. Claims exist only for objects analysed with a model; a claim is visible only with its object. Exit 2 for an unknown `--kind` or a claim ID that is not `<object>/claim/<n>`, 3 for an unknown object or claim.

## Next Steps

- Open the whole object: [show.md](show.md) · Entities a claim is about: [entity.md](entity.md) · Re-derive older objects: [upgrade.md](upgrade.md)
