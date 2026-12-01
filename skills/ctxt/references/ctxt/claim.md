# `ctxt claim`

List and show the claims extracted from objects: one statement each, kept with the verbatim passage that states it and where that passage sits in the object's text. `links` shows how claims of different objects, in any language, duplicate, complement, supersede or contradict each other.

- **Use `claim`** to find what documents say, in the language they said it, with the quote to prove it. For whole objects use [list.md](list.md) or [find.md](find.md).

## Execution Profile

- **Side effect**: `read` (all subcommands)
- **Idempotency**: `yes`

## Subcommands & Flags

```bash
ctxt claim list [--object <id>] [--entity <slug>] [--lang <code>] [--kind <kind>] [--limit <n>]
ctxt claim show <object_id>/claim/<n>
ctxt claim links <object_id | claim_id> [--type <type>] [--limit <n>]
```

| Flag | Subcommand | Default | Purpose |
|---|---|---|---|
| `--object <id>` | `list` | `""` | Only the claims of this object |
| `--entity <slug>` | `list` | `""` | Only claims about this entity (slug, `@ns.slug` or URI) |
| `--lang <code>` | `list` | `""` | Only claims whose passage is in this language (`fr`, `en`, ...) |
| `--kind <kind>` | `list` | `""` | `fact`, `event`, `decision`, `open_question` or `commitment` |
| `--limit <n>` | `list` | `50` | At most this many (500 max) |
| `--type <type>` | `links` | `""` | `duplicates`, `complements`, `supersedes` or `contradicts` |
| `--limit <n>` | `links` | `100` | At most this many (1000 max) |

## Agent Recipes

```bash
ctxt claim list --object obj_01H --format json
ctxt claim list --entity concept/allemagne --lang fr --format json
ctxt claim show obj_01H/claim/0 --format json   # quote, quote_start, quote_end, source_verified
ctxt claim links obj_01H --format json          # type, from, to, confidence, reason, order_unknown, number_mismatch
ctxt claim links obj_01H/claim/2 --type contradicts --format json
```

A link reads `from -[type]-> to`; for `supersedes`, `from` is the newer claim, and only when both claims' dates order them (otherwise it is `contradicts` with `order_unknown`). `duplicates` and `complements` carry no direction. Links come from a background job that judges each pair once with a local model; an object with none may have no other object sharing an entity, no local model, or a `link_truncated` cut.

A claim's `quote` is copied from the object's text and `quote_start`/`quote_end` are character offsets into `raw_content`. Claims exist only for objects analysed with a model; a claim is visible only with its object. Exit 2 for an unknown `--kind` or `--type`, or a claim ID that is not `<object>/claim/<n>`, 3 for an unknown object or claim.

## Next Steps

- Open the whole object: [show.md](show.md) · Entities a claim is about: [entity.md](entity.md) · Re-derive older objects: [upgrade.md](upgrade.md)
