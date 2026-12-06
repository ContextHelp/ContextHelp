# ADR-090 – `ctxt content`: One Generation Command (Named Types, Free Prompt, Template Fill)

> **Status:** Accepted
> **Date:** 2026-12-05 (accepted 2026-12-05)
> **Author:** jadb
> **Applies to:** ctxt (CLI), dPKMS (generation endpoint, MCP), sharing
> **Supersedes:** None
> **References:** ADR-038 (agent integration, MCP `compose()` commitment), ADR-049 (edges), ADR-065 (pluggable adapters), ADR-066 (ambient capture), ADR-067 (sessions), ADR-068 (MCP read surface), ADR-076 (media as text representations), ADR-077 (ctxt is a pure API client), ADR-080 (sharing, content classes), ADR-088 (collections, Proposed)

---

## Context

`ctxt compose <type>` (`cmd/ctxt/cmd/compose.go`) is the only generation command. Probe of the code at this commit:

- **It is not generative.** `internal/composition/composition.go:34` (`Compose`) and `:55` (`WithCitations`) print one `## <object id>` section per object with a snippet (summary, else first 500 characters of raw content) and an appended `[ref:ID]` reference table. No LLM runs. The package comment says "pure formatting".
- **Four fixed types**: `brief`, `plan`, `summary`, `draft` (`compose.go:108-114`). The type only changes the H1; the four outputs have the same shape.
- **Runs in ctxt.** `runCompose` lists objects through the dpkms client (`compose.go:132`) and renders locally (`:150`, `:153`). The same renderer is also wired as `Service.Compose` / `ComposeWithCitations` (`internal/service/service.go:1698,1705`) and into the TUI (`internal/tui/adapter.go:145`, `internal/tui/modals/compose.go`) and the REPL pipe `find ... | compose <type>` (`internal/repl/dispatch.go:76`). There is no dpkms HTTP route for it.
- **Scope** (`composeFilter`, `compose.go:180`): `--tagged` (any/required/optional, `internal/tagfilter`), `--mention`, `--since`, `--until`, hard `Limit: 100` newest objects (`:188`). `dpkmsclient.ObjectFilter` (`internal/dpkmsclient/objects.go:30`) also has `Type`, `Subtype`, `Pipeline`, `SourceKey`, `Status`, `MetaType`, `Topic`, `Person`, `SourceType`. It has **no** session, collection, source-path or id-set filter, although `KnowledgeObject.SessionID` exists (`internal/storage/types.go:65`).
- **Output**: stdout, or `--output-file` (mode 0600); `--export markdown|json` (JSON carries `type`, `content`, `citations`, `source_ids`, `generated_at`, `composition.go:17-27`). Nothing is stored: the result is not an object and has no edges to its sources. Registered `IdempotencyNo` (`compose.go:86`), `SideEffectWrite`, although it writes nothing.
- **Citations**: inline `[ref:ID]`; `internal/citation` has `ParseCitations`, `ValidateCitations`, `BuildReferenceTable`. The composition path never calls `ValidateCitations`, because nothing it prints can be wrong; a model-written body can.
- **MCP**: ADR-068 plans `compose(template, scope?, profile?)` as a read-only bridge over "saved compose templates" and a scope DSL (`--session`, `--since`). It was not built: `internal/mcp/` holds the scaffold, `schema` and `search` only (`server.go:13` lists compose as "Phase A extension"). No compose-template registry exists.
- **Templates**: the only templates in the tree are share-policy presets (`internal/sharing/templates.go`) and service-manager unit files (`cmd/ctxt/templates`, `cmd/dpkms/templates`). None is a content template.
- **LLM access**: providers (`internal/providers/llm*.go`, `LLMProvider.Generate`, `Replier`) are built and configured in dpkms for pipeline steps; ctxt holds none (ADR-077 §1: every command goes through the API; knowledge-level decisions stay server-side). Pipeline steps that call a model report it (`internal/pipeline/generative.go`), degrade to heuristics when none is usable, and honour local-only provider rules.
- **Watched folders**: ADR-066 ambient sources and `internal/adapter/watched-fs` (fsnotify delta adapter, paths from policy) ingest files as ordinary objects. Scoping "the results in a folder ctxt watches" therefore needs a source-path (or adapter/source-key prefix) filter that does not exist yet.
- **Collections**: ADR-088 part 2 (Proposed, not on the development branch as code) defines `collections` / `collection_items`. A collection is a scope source once it ships.
- **Derivation edges**: `derives_from` (`storage.EdgeTypeDerivedFrom`, `internal/storage/node_identity.go:33`) and the `derived-from` link type (`internal/graph/linktypes.go:19`) exist; `internal/representation/emit.go:210` already emits `derives_from` edges for derived text. Content classes and share policies are ADR-080.

Requested capability: one command that (a) makes the named types, (b) takes a free instruction such as `ctxt content "into a 10 slide presentation"`, (c) fills a template from scoped knowledge (for example a personalised cold email from research results in a watched folder), and that an external publishing job (a "curator") can call to turn captures into shareable pieces with a real title, one or two justified topics and duplicates merged, instead of copying raw captures.

---

## Decision

1. **Name.** The command is `ctxt content`. `compose` stays as a permanent alias (same flags, same output for the four named types) with no deprecation warning; scripts, the REPL pipe and the TUI keep working. Help text and docs use `content`.
2. **Three modes, one engine, one scope.**
   - **Named type**: `ctxt content brief|plan|summary|draft [scope]`. Positional is exactly one of the four type words.
   - **Free prompt**: `ctxt content "<instruction>" [scope]`. Any positional that is not a type word; `--prompt` forces prompt mode when the instruction is a type word.
   - **Template fill**: `ctxt content --template <file> [scope]`.
   - The modes differ only in the instruction given to the generator; scope selection, citation checking, output, storage and API are shared.
3. **One scope model** (CLI flags, API body and MCP argument carry the same object):

   | Field | Flag | Meaning |
   |---|---|---|
   | tags | `--tagged` | existing any/required/optional grammar |
   | mention | `--mention` | existing |
   | time | `--since`, `--until` | existing, on `created_at` |
   | collection | `--collection <id>` | members of an ADR-088 collection (reserved until it ships) |
   | source | `--source <spec>` | watched folder path prefix, adapter name or source-key prefix |
   | session | `--session <id>` | one ADR-067 session |
   | ids | `--id <id>` (repeatable) | explicit objects; used by callers that already chose their input |
   | query | `--query <text>` | optional semantic narrowing inside the other filters |

   Fields AND together; an empty scope is a usage error (no silent "everything"). The fixed 100-newest cap becomes a context budget: objects are ranked (tag matches, then query relevance, then recency) and packed to the model's budget; the response reports `used` and `dropped` object counts so truncation is visible. Generated objects are excluded from scope unless `--include-generated`, so output is never fed back as source by accident.
4. **Execution is server-side, on its own provider role.** dpkms gains `POST /api/v1/content` (mode, instruction or template, scope, format, options) and returns the result. ctxt stays a pure client (ADR-077); no ctxt-side model keys. Generation uses a separate **`content` provider role** (decision 14); when it is unset the pipeline's `llm` provider is used. Named types are real generations with fixed per-type prompts (brief = decisions and open items, plan = ordered actions with owners, summary = faithful condensation, draft = publish-ready prose). `--no-llm` keeps the deterministic listing (today's renderer) for named types; with no usable provider, named types fall back to it with a `degraded: true` marker and a stderr notice. **Prompt and template modes fail with a prerequisite error (exit 70)** rather than emit invented text.
5. **Citations are mandatory and verified.** The generator must cite `[ref:ID]` for each claim. The server runs `ValidateCitations` against the scoped object set and rejects or strips any citation to an id outside scope (a hallucinated id never ships). The result always lists `sources` (every object used, with a `cited: bool`). `--no-citations` is kept for plain output.
6. **Template fill rule.** A template fills a slot only from cited knowledge:
   - Slot syntax: `{{name}}` required, `{{name?}}` optional, `{{name: instruction}}` with a hint to the generator, `\{{` escapes. Everything outside `{{ }}` is copied verbatim. Names are `[a-z][a-z0-9_.]*`.
   - A filled slot must come with the supporting object id **and a quoted span that occurs in that object's text**; the server checks the span by string match, and the filled value must itself appear inside that quote (same normalisation). No match, no source, a source outside scope, or a value outside the quote means the slot is **unfilled**.
   - An unfilled slot is left in the output as `[[UNFILLED: name]]` (visible, greppable, not a plausible-looking guess). Optional unfilled slots are removed with their line only when the template marks the line `{{? ...}}`; otherwise they also stay marked.
   - The result carries per-slot provenance: `{slot, value, source_id, quote, status: filled|unfilled}`. `--strict` exits non-zero (exit 2-class usage/validation) when any required slot is unfilled; the default exits 0 and reports the count.
   - Template files are plain text or markdown; the first lines may carry optional front matter (`format`, `description`). No template engine: no conditionals, loops or function calls in v1.
7. **Output formats** (`--format`): `markdown` (default), `slides` (markdown, one slide per `---`-separated block, first line `# title`; honours a requested count such as "10 slides"), `email` (`Subject:` line, blank line, plain-text body, no markdown), `json` (envelope below). Inference for prompt mode: an explicit `--format` wins, then the instruction (slides, email), then markdown. The JSON envelope is `{mode, type?, title, topics[], body, format, citations[], sources[], unfilled[], degraded, generated_at, object_id?}`.
8. **Structured title and topics.** In prompt and named modes `--format json` (or `--titled`) asks the generator for a real title and at most two topics, each with a one-line justification drawn from the scoped text. The server enforces the limit (more than two is truncated by justification strength, none without justification) and rejects topics that cite nothing.
9. **Storage is opt-in and linked.** Default: print, nothing stored. `--save` stores the result as an object (`type=generated`, `subtype` = type word, `prompt`, or `template`) with metadata `{mode, instruction_or_template_digest, scope, model, generated_at}` and a `derives_from` edge to every cited source. The object is **private by default**: no sharing tag, no share-policy match beyond what its content classes and the owner's existing policies already decide, and its content classes are the **union of its sources' classes** (a derived piece is never less classified than its inputs). A caller can add tags explicitly (`--tag`); ctxt never adds a sharing tag itself. Saves are idempotent on a source key of `hash(mode, instruction/template, sorted source ids and content hashes)`: a repeat run with unchanged inputs reinforces the existing object instead of creating a duplicate; `--new` forces a new one.
10. **Privacy and egress.** Scope selection runs under the caller's principal and its share-policy ceilings (ADR-080): generation never reads objects the caller cannot read. For a **hosted** content provider, objects of the `personal` class and encrypted objects (`Encrypted`) are dropped from the input and counted in `dropped`, unless the owner explicitly allows them in the role's config (decision 14). A local provider (Ollama, loopback or private-network endpoint) sees everything the caller can read. The generated text is untrusted output: it is stored with the classes of decision 9, and a publishing caller still applies its own gate (decision 12).
11. **API and MCP surface.** HTTP: `POST /api/v1/content` with scopes `content:generate` (read side: scope, call model, return text) and `content:save` (write side: store, edges). MCP: a `content` tool exposing generate **without save**, which keeps ADR-068's "no tool mutates" rule; it replaces the unbuilt `compose(template, scope?)` tool, and the `template` argument there becomes inline template text (no registry in v1, decision 13). Saving through MCP is a separate, later decision.
12. **External curator.** A publishing job calls `ctxt content` (or the HTTP endpoint) with `--id` for the cluster it chose (a merge instruction handles duplicates: "merge into one piece, keep every distinct fact"), `--format json`, `--save`. It receives `title`, `topics[]` and `body`, runs its own fail-closed privacy gate on the generated body, and only then adds the sharing tag itself. The generator never tags for sharing and never publishes; the curator keeps both decisions.

13. **Settled calls.**
    - Quote check: exact substring after whitespace and case normalisation; no fuzzy, number or date matching. The filled value must appear inside the matched quote under the same normalisation; a value outside it leaves the slot unfilled. A quote of fewer than three characters supports nothing.
    - Unfilled slots: `[[UNFILLED: name]]` marker, exit 0 by default, `--strict` exits non-zero.
    - `--save` is opt-in; the default prints and stores nothing. The curator passes it.
    - MCP is generate-only in v1; saving over MCP needs its own decision.
    - Templates are files (`--template <file>`) or inline text through the API and MCP in v1; no stored template objects.
    - `generated` objects are indexed and searchable, excluded from default scopes (decision 3), and flagged in `ctxt find` output.
    - `compose` stays a permanent, silent alias.
14. **The `content` provider role.** A role beside `llm`, `vision` and `embedding` in the `providers` config block, built by the same factory, with the same backends (`auto | openai | anthropic | openai-compatible | ollama | stub`), secret handling (`api_key_env`) and `timeout`. Unset means the pipeline's `llm` provider. Config shape:

    ```yaml
    providers:
      llm:                      # pipeline steps, unchanged
        backend: ollama
        model: llama3
      content:                  # generation; omit to reuse llm
        backend: anthropic
        model: <model id>
        api_key_env: ANTHROPIC_API_KEY
        timeout: 10m
        egress:
          allow_classes: []     # classes sent to a hosted backend despite the default drop
          allow_encrypted: false
    ```

    `egress.allow_classes` and `allow_encrypted` default to empty and false, so a hosted content provider receives neither `personal`-class nor encrypted objects until the owner lists them. They have no effect on local backends. A per-pipeline override does not apply: the role is not a pipeline step. A stub backend can never satisfy a quote check, so tests exercise the unfilled path.

---

## Rationale

- **Rename, not a second command.** One generation surface avoids two scopes, two citation paths and two storage rules. Keeping `compose` as an alias costs nothing and protects the REPL pipe, the TUI and scripts.
- **Server-side execution, separate role.** Providers, credentials, local-only rules and cost recording live in dpkms; a separate `content` role lets generation use a different (for example local-only, or a stronger hosted) model and egress policy than ingestion, falling back to `llm` when unset; duplicating a provider stack in ctxt would break ADR-077. It also gives MCP and the curator the same path as the CLI with no second implementation. Cost: the CLI needs a reachable instance (already true for every ctxt command).
- **Failing closed for prompt/template.** The old renderer could never invent anything, so degrading was safe. A silent fallback for free prompt or template fill would print something that looks generated and is not; an error is the honest answer.
- **Verified quotes for template fill.** "Only fill from cited knowledge" is unenforceable by prompting alone. A required id plus a quote that string-matches the source turns the rule into a check the server can run, and the unfilled marker makes gaps visible to the human who reviews an outbound email.
- **Opt-in storage with taint propagation.** Printing by default keeps today's behavior and keeps ad-hoc prompts out of the store. Saved pieces become first-class (searchable, citable, linked) and inherit the strictest class of their inputs, so generation cannot launder a private object into a shareable one.
- **Generator does not tag.** Splitting "write" from "decide to share" keeps the privacy decision with the component that owns the gate.
- **Alternatives rejected.**
  - *Keep `compose` and add `ctxt generate`:* two commands, two surfaces for one idea.
  - *Client-side LLM in ctxt:* breaks ADR-077, scatters keys and egress rules.
  - *Full template engine (Go text/template, Handlebars):* logic in templates invites unverifiable fills and prompt injection through template code; slots plus a verified-quote check is enough for v1.
  - *Store every result by default:* clutters the store with throwaway prompts and risks accidental sharing.
  - *Free-form citations (no verification):* a model-invented `[ref:ID]` looks identical to a real one.

---

## Consequences

### Positive
- Three requested modes and the curator use case share one path, one scope, one citation check.
- Template output is auditable: every filled value points to a quote; every gap is visible.
- Generated pieces are objects with provenance edges and inherited classes.
- MCP gets a real `content` tool without breaking its read-only rule.

### Negative
- A new server endpoint, two ADR-023 scopes, and filters (session, collection, source path, id set) that do not exist in `ObjectFilter` today.
- LLM cost and latency on a path that was free and instant; non-deterministic output.
- Quote verification makes template filling stricter than a user may expect (paraphrased facts stay unfilled).
- Hosted-provider egress of scoped content is a new exposure; the default drops `personal` and encrypted objects, and widening it is an explicit config act.

### Neutral or Considerations
- Existing `compose` output for named types is unchanged only while no provider is usable; with one, the four types become real generations. Consumers that parsed the old shape (`## <id>` sections) should use `--no-llm` (below).
- `--no-llm` is kept for named types as an explicit deterministic mode (the current renderer) and for tests.
- Slides output is markdown only; rendering to a deck is out of scope.

---

## Implementation Notes

Phasing (each a separate change, none in this ADR):
1. Rename: `content` command, `compose` alias, same behavior (still the deterministic renderer). Shared scope struct and flags.
2. Server: `POST /api/v1/content`, ObjectFilter extensions (session, source path, id set, later collection), context packing, generator prompts for the four types, citation validation, `degraded` handling, `--no-llm`.
3. Free-prompt mode and formats (`slides`, `email`, `json` envelope, title/topics).
4. Template fill: parser, slot instructions, quote verification, `[[UNFILLED: ...]]`, provenance output, `--strict`.
5. `--save`: `generated` object, `derives_from` edges, class union, source-key idempotency, exclusion from scope.
6. MCP `content` tool (generate only); docs and end-to-end tests with a stub provider (the stub must be unable to satisfy quote checks, so tests prove the unfilled path).
7. Curator integration lives with the curator, against the HTTP/CLI contract above.

Tests that must exist before accepting: prompt injection inside a scoped object cannot make a template slot filled without a matching quote; citation to an out-of-scope id is stripped or rejected; `--save` output carries the union of source classes and no sharing tag; empty scope is a usage error; no-provider prompt mode exits 70.

---

## References

- `cmd/ctxt/cmd/compose.go`, `internal/composition/composition.go`, `internal/citation/citation.go`
- ADR-068 (MCP read surface), ADR-077 (pure API client), ADR-080 (sharing and content classes), ADR-088 (collections)
