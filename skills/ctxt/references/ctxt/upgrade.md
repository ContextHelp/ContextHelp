# `ctxt upgrade`

Manage `ctxt` binary self-upgrades (`check`, `install`, `notes`, `snooze`) and orchestrate `dpkms` corpus upgrade work (`plan`, `run`, `rederive`, `status`). Use global `--server <url>` for non-default instances.

- **Use `ctxt upgrade`** for the `ctxt` binary and corpus re-ingest upgrades.
- **Use `dpkms upgrade`** for updating the `dpkms` binary itself ([../dpkms/upgrade.md](../dpkms/upgrade.md)).

## Execution Profile

| Subcommand | Side effect | Idempotency |
|---|---|---|
| `check`, `notes`, `plan`, `status` | `read` | `yes` |
| `rederive` | `write` (derived data only; `--dry-run` reads) | `conditional` |
| `install`, `snooze` | `write` | `yes` |
| `run` | `write` (corpus re-ingest) | `conditional` |

## Subcommands & Flags

```bash
ctxt upgrade check | notes | install | snooze
ctxt upgrade plan
ctxt upgrade run [--filter <expr>] [--where <sql>] [--rate-limit <n>] [--budget <usd>] [--all --i-understand-the-cost <sha>]
ctxt upgrade rederive [--dry-run | --yes] [--language <codes>] [--rate-limit <n>] [--budget <usd>]
ctxt upgrade status [--watch] [--interval <sec>]
```

| Flag | Subcommand | Default | Purpose |
|---|---|---|---|
| `--filter <expr>` | `run` | `""` | Narrow affected objects (e.g. `pipeline=text.short@v0`) |
| `--where <sql>` | `run` | `""` | SQL WHERE escape hatch |
| `--rate-limit <n>` | `run` | `0` | Max re-ingests/sec (`0` = unbounded) |
| `--budget <usd>` | `run` | `0` | Cumulative model cost ceiling in USD: llm, vision, summarization, embedding calls (`0` = unbounded); refuses calls no price is known for |
| `--all` | `run` | `false` | Execute bucket-3 full-corpus re-ingest |
| `--i-understand-the-cost <sha>` | `run` | `""` | Consent SHA from release notes (**required** with `--all`) |
| `--language <codes>` | `rederive` | `""` | Only documents in these languages (`fr,es`, `unknown`) |
| `--yes` | `rederive` | `false` | Apply (required unless `--dry-run`) |
| `--budget <usd>` / `--rate-limit <n>` | `rederive` | `0` | As for `run`; a budget also lets hosted-model groups run |
| `--watch` / `--interval <sec>` | `status` | `false` / `2` | Poll until idle |

`rederive` also runs the knowledge steps ADR-087 adds: after each object it links its claims (local models only), once per batch it runs the entity merge pass, and it reports entities the re-derive left with no mention. `--dry-run` previews them (`plan.links` in JSON); `status` shows the claim-link jobs, the merge pass and the stale-entity count. The path for a live instance (copy, dry run, by language, review queue) is `docs/operations/runbooks/upgrade-knowledge.md`.

## Agent Recipes

```bash
ctxt upgrade plan --format json
ctxt upgrade run --filter "pipeline=text.short@v0" --rate-limit 5 --budget 2.50
ctxt upgrade rederive --dry-run --format json
ctxt upgrade rederive --language fr --yes
ctxt upgrade status --format json
```

## Next Steps

- Track spawned re-ingest jobs: [job.md](job.md)
