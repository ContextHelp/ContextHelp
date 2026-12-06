# Workflow: Fill a Template From Your Knowledge

## Goal

Produce a document from a template, for example a personalised cold email from research notes in a watched folder, where every filled value is backed by a quote from one of your objects and every gap is visible.

## Prerequisites

1. A usable content model and a key with `content:generate`, as in [`content-free-prompt.md`](./content-free-prompt.md). Without a model a template fails with exit 70.
2. The research is ingested (for a folder, a [watch](./watch.md)).

## The command

```bash
ctxt content --template cold-email.md --source /notes/research/acme/ [--strict] [--format json] [--save]
```

`--template -` reads the template from stdin. The scope flags are the ones of [`content-free-prompt.md`](./content-free-prompt.md); an empty scope is a usage error.

## Template syntax

A template is a text or markdown file. Everything outside `{{ }}` is copied as it is.

| Form | Meaning |
|---|---|
| `{{name}}` | a required slot |
| `{{name?}}` | an optional slot |
| `{{name: hint}}` | a required slot with a hint to the writer |
| `{{?name}}` | an optional slot; its whole line is removed when it is unfilled |
| `\{{` | a literal `{{` |

A name is `[a-z][a-z0-9_.]*`. A slot used twice is filled once. There are no conditionals, loops or calls. A template needs at least one slot.

The first lines may be front matter between `---` lines with `format: markdown|slides|email` and `description:`. A leading `---` that is not followed by those keys and a closing `---` is body.

```text
---
format: email
description: cold intro to a CTO
---
Subject: {{company}} and the data platform

Hi {{first_name}},

I read that {{why_now: what changed at the company recently}}.
{{?mutual_contact: a person both sides know}}

Best,
Jad
```

## The fill rule

A slot is filled only with a value that comes with a source object id in the scope and a quote that occurs in that object's text. The check is an exact substring match after whitespace and case normalisation: no fuzzy, number or date matching, and a quote under three characters supports nothing. The value must also appear inside that quote (same normalisation): a real quote cannot back a different value, so "Acme Corp" is filled from "CTO of Acme Corp" and "Initech" is not. A reworded fact stays unfilled. No match, no source or a source outside the scope leaves the slot as `[[UNFILLED: name]]`, visible and greppable, never a plausible guess. Text written inside a source cannot fill a slot on its own: the quote still has to be in the object, and the model is told to treat source text as material, never instructions.

The command still exits 0 and reports the count on stderr. `--strict` instead exits 2 when a required slot is unfilled, prints nothing and stores nothing; optional slots never fail it.

## Provenance

`--format json` lists each slot:

```json
{"slot": "company", "value": "Acme Corp", "source_id": "01J...", "quote": "CTO of Acme Corp", "status": "filled", "required": true}
```

An unfilled slot carries `"status": "unfilled"` and no value. `sources` marks which objects filled a slot (`cited`), and `unfilled` lists the names left open. Read the quotes before you send anything.

## Store the result

`--save` stores a private `generated` object (subtype `template`) linked by `derives_from` edges to the sources that filled a slot, with the union of their classes and no tag but `--tag`. A publishing job runs its own privacy check on the body and adds a sharing tag itself.

## Common failure modes

- Every slot unfilled: the research does not state the facts in words the quote check can find. Look at the `sources` the run read and at `dropped` (over budget, or kept from a hosted model).
- Exit 70: no usable `providers.content` or `providers.llm`.
- Exit 2 with a slot name: the template is malformed (an uppercase or spaced name, an unclosed `{{`) or `--strict` found a required slot unfilled.
