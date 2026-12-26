# Workflow: Content From a Free Instruction

## Goal

Write text from a scope of your own knowledge with an instruction you type: "into a 10 slide presentation", "a cold email to the CTO", "merge into one piece, keep every distinct fact". Every claim cites the object it comes from.

## Prerequisites

1. A model the instance can call: `providers.content`, or `providers.llm` when that is unset. See [`../../environment-variables/ai-providers.md`](../../environment-variables/ai-providers.md). Without one, an instruction fails with exit 70 rather than print invented text.
2. A key with `content:generate`. The `admin` role holds it; `reader` and `writer` do not. Storing a result needs `content:save` as well. See [`../reference/config-and-permissions.md`](../reference/config-and-permissions.md).
3. Content already ingested.

## The command

```bash
ctxt content "<instruction>" [scope] [--format markdown|slides|email|json] [--titled] [--save]
```

The positional is an instruction when it is not one of `brief`, `plan`, `summary`, `draft`. `--prompt` makes a type word an instruction.

```bash
ctxt content "into a 10 slide presentation" --tagged launch --since 1w --format slides
ctxt content "a personalised cold email to the CTO" --source /notes/research/ --format email
ctxt content "merge into one piece, keep every distinct fact" --id a1 --id a2 --id a3 --format json
```

## Scope

One scope model, the same in the CLI, the API body (`scope`) and the MCP tool. Fields AND together. An empty scope is a usage error.

| Field | Flag | Selects |
|---|---|---|
| tags | `--tagged` | `a,b` any, `+a,+b` all, `+a,b` a required and b ranking |
| mention | `--mention` | objects mentioning `@ns.slug` or a `ctxt://` URI |
| time | `--since`, `--until` | creation time |
| source | `--source` | a watched folder path prefix, an adapter name or a source-key prefix |
| session | `--session` | one session |
| ids | `--id` (repeatable) | exactly these objects |
| query | `--query` | narrows the rest to full-text hits holding every word |
| collection | `--collection` | reserved; refused until collections ship |

Objects are ranked (tags matched, then relevance to `--query`, then newest) and packed into the model's budget (`providers.content.context_chars`, 60000 by default). The note on stderr says how many were used and how many were left out. Objects this command saved are left out unless `--include-generated`, so output never feeds back as source by accident.

## Output formats

`--format` is the global flag; `content` also takes `slides` and `email`.

| Format | Result |
|---|---|
| `markdown` | the default; a reference table of cited sources follows the text |
| `slides` | markdown, a `# title` first line, one slide per `---` block; "10 slides" in the instruction is honoured |
| `email` | `Subject:` line, a blank line, plain text |
| `json` (or `yaml`) | one document: `mode`, `title`, `topics`, `body`, `format`, `citations`, `sources` (each with `cited`), `stripped_refs`, `unfilled`, `degraded`, `used`, `dropped`, `model`, `generated_at`, `object_id` |

With no `--format`, the instruction decides: one that says slides, a deck or a presentation gives `slides`; one that says email gives `email`; otherwise `markdown`. An explicit `--format` wins.

`--titled` (implied by `json`) asks the model for a real title and at most two topics, each with a one-line justification drawn from the text and the ids it rests on. The server drops a topic with no justification or no cited object in scope, and keeps the two best supported.

`--output-file <file>` writes the text with mode 0600.

## Citations

The model must cite each claim as `[ref:ID]`. The server checks every id against the objects the model was given: an id outside them is removed from the text and listed in `stripped_refs`, and text that cites nothing in scope is refused (exit 6, retry). `--no-citations` removes the markers from the printed text after the check.

## Store the result

```bash
ctxt content "weekly digest" --tagged weekly --since 1w --format json --save
```

`--save` stores a `generated` object: private, linked by `derives_from` edges to every source it cites, classed as the union of those sources' classes, carrying no tag unless you pass `--tag`. The command never adds a sharing tag; whether to share is the caller's decision. The same inputs again reinforce the stored object; `--new` stores another. A degraded listing is not stored.

## Privacy

A hosted model (a vendor API, or an endpoint that is not loopback, on the private network or in `providers.local_hosts`) is never sent objects of the `personal` class (an object or any of its parts) or encrypted objects, unless `providers.content.egress` allows them. They count in `dropped`. A local model sees everything the key can read. Generation is the owner's: a restricted viewer is refused (403).

## Exit codes

| Code | Meaning |
|---|---|
| 0 | done; also a named type whose scope matched nothing |
| 2 | usage: empty or malformed scope, unknown format, `--new`/`--tag` without `--save` |
| 3 | an instruction whose scope matched nothing |
| 5 | the key lacks `content:generate` (or `content:save` with `--save`) |
| 6 | the model's text cited nothing in scope, or did not answer in shape; retry |
| 70 | no usable model, or a model that cannot be reached, for an instruction or a template; or dpkms unreachable |

## API and MCP

`POST /api/v1/content` takes `{mode, type | instruction | template, scope, options}` and answers the JSON document above. Scope `content:generate`; `options.save` also needs `content:save`. The MCP `content` tool takes the same scope and options except save and returns the document; nothing is stored through MCP. A key needs `content:generate` as well as `read:mcp`.

## Related references

- [`composition-reporting.md`](./composition-reporting.md) — the named types
- [`content-template-fill.md`](./content-template-fill.md) — templates
- [`mcp-agents.md`](./mcp-agents.md)
