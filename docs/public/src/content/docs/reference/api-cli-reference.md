---
title: API and CLI Reference Map
description: This page maps practical operations to current CLI commands and API endpoints.
---

This page maps practical operations to current CLI commands and API endpoints.

## Command map (current runtime)

### Ingestion and jobs

```bash
ctxt analyze <content> [--type text|url|image|audio|video|feed|auto] [--file <path>] [--wait]
ctxt import chrome --file <bookmarks.html> [--dry-run] [--max-items N] [--pipeline <name>] [--server <url>]
ctxt import onedrive --drive-id <id>|--drive-folder <id>:/path|--item-ref <id>/<item-id>|--shared-with-me [--token <token>] [--since <RFC3339>] [--include-ext .pdf] [--max-items N] [--dry-run]
ctxt import pinboard [--token <token>] [--file <pinboard.json>] [--since <RFC3339|YYYY-MM-DD>] [--tag <tag>] [--max-items N] [--dry-run]
ctxt import raindrop --collection-id <id>|--all [--token <token>] [--since <RFC3339|YYYY-MM-DD>] [--tag <tag>] [--query <text>] [--max-items N] [--dry-run]
# Story-target importer surface (US-0300 to US-0317):
# ctxt import <source> [source-specific flags]
ctxt job list [--state pending|running|completed|failed|cancelled] [--limit N] [--offset N]
ctxt job status <job_id>
ctxt job retry <job_id>
ctxt job cancel <job_id> --confirm-token=<token>
# On the dpkms host, against its local store:
dpkms job list|status|log|retry|cancel
```

### Retrieval and inspection

```bash
ctxt find "<natural-language query>" [--limit N]
ctxt find "<query>" --explain                     # per-signal score breakdown
ctxt find "<query>" --graph [--no-browser]        # interactive search graph (see workflows/search-graph.md)
ctxt find "<query>" --graph --format json|yaml    # search graph as JGF
ctxt find "<query>" --graph -o <file>.html|.json|.yaml|.graphml|.gexf
ctxt find "<query>" [--tagged <tags>] [--since <date>] [--until <date>] [--mentioned-since <date>] [--mentioned-until <date>]
ctxt list [--type <type>] [--tagged <tags>] [--since <date>] [--until <date>] [--mentioned-since <date>] [--mentioned-until <date>] [--q "<query>"]
# <tags>: a,b any | +a,+b all | +a,b a required, b optional; more matched tags rank higher. <date>: 3d 42h 1w 30m 1M yesterday today YYYY-MM-DD RFC3339
# see workflows/tag-and-date-filters.md
ctxt show <object_id> [--raw] [--format json|yaml]
ctxt export <object_id> [--format yaml]
```

### Composition

```bash
ctxt compose brief|plan|summary|draft [--tagged <tags>] [--mention @entity.slug] [--since <date>] [--until <date>] [--output-file <file>]
```

### Profiles and config

```bash
ctxt profile list
ctxt profile view <name>
ctxt profile create <name> --config <file>
ctxt profile set <name>
ctxt profile unset <name>
ctxt profile rm <name> --confirm-token=<sha>
ctxt config show|path|validate|edit
```

### Registry operations

```bash
ctxt registry list
ctxt registry info <name>
ctxt registry add <name> <url>
ctxt registry sync <name>
ctxt registry pending [--registry <name>]
ctxt registry approve <id>... | --all --registry <name>   # --confirm-token=<sha>
ctxt registry reject <id>...
ctxt registry delete <name> --confirm-token=<sha>
```

### Focus profiles (`dpkms`)

The instance's focus profiles live in its config file. These commands edit that file (run as the user who owns it), never through an instance's API. A running instance that reads the file is sent the reload signal (SIGHUP, as `dpkms reload`) and reloads it; with none running, the change applies at next start.

```bash
dpkms profile list [--format json]
dpkms profile create <name> [--description <text>] [--tag <tag>]... [--default]
dpkms profile edit <name> [--description <text>] [--tag <tag>]... [--untag <tag>]... [--tags <a,b>] [--default[=false]]
dpkms profile rm <name> --confirm-token=<sha>
dpkms profile schema add-type|add-topic|add-rule|remove-type|remove-topic <name> ...
```

- **Name**: a name or `namespace:name`; each part lowercase letters, digits, hyphens and underscores, starting with a letter or digit, at most 64 characters, exactly one `:` between namespace and name. Anything else exits 2, naming the part that broke. The name is fixed once created: to rename, create the new profile and `rm` the old one.
- **create**: `--description` defaults to a placeholder; `--tag` is repeatable (repeats are dropped). A name the instance already defines exits 4.
- **edit**: changes only the fields its flags name. `--description ""` removes the description. `--tag` adds (one already there is kept), `--untag` removes every tag equal to it ignoring case and joiners (one not there changes nothing), `--tags` replaces the whole set (`--tags ""` removes every tag) and is refused beside `--tag` or `--untag`. No flag exits 2; a profile the instance does not define exits 3. An edit that changes no value writes nothing, asks no instance to reload and reports no updated field (`"updated": []`, `"applies": "unchanged"` in `--format json`).
- **Values**: profile tags follow the rule object tags follow: a leading `#` is dropped, in a plain tag each joiner (`tags.joiner`: `-` and `_` by default) is stored as a space, a prefixed tag (`lang:go`) is kept as written, case is kept, and a tag equal to an earlier or existing one ignoring case and joiners is not added. A `--tag` or `--untag` value names exactly one tag (`--tag machine-learning` is stored as `machine learning`); `--tags` separates tags by commas or spaces. Exit 2, nothing written: a value naming no tag or more than one (`--tag ""`, `--tag "a b"`, `--tags "#"`); a control, bidirectional-control or zero-width character; a tag over 256 bytes; more than 100 values in one flag, or an edit leaving a profile more than 100 tags; one tag given to both `--tag` and `--untag`. A description is one line without control characters: a line break, a tab or an ANSI escape exits 2.
- **Default**: `--default` makes the profile the instance default: `profile.default` names it and no other profile in the file stays marked `default: true`. `edit --default=false` on the default, or `rm` of the default, leaves the instance with no default when more than one profile remains; with a single profile, it stays the default. `create --default` and `edit --default[=false]` are checked against every config file the instance loads (system, user, project, `-c`) and the environment: when another source sets the default so the edit would not take effect, or the merged config would have two defaults, the edit is refused (exit 4) naming that source, and nothing is written. The project file checked is the one found from the current directory, while an instance reads the one of the directory it was started in: run the command there. A running instance started with `--profile` keeps that default until it restarts.
- **list**: each profile with its description and tags, the default marked `*`, and `No default` when the instance has none. `--format json` gives `{"default": "<name or empty>", "profiles": [{"name", "description", "tags", "default"}]}`.

### Pipeline and infrastructure (`dpkms`)

```bash
dpkms serve [--port 8080] [--grpc-port 9090] [--cookie-bridge-port 9377] [--workers N] [--public]
dpkms pipeline list|show|create|archive|unarchive|remove
dpkms pipeline enqueue [--pipeline <name>] [--type <type>] [--wait] <content>
dpkms pipeline step list|install|uninstall
dpkms pipeline step registry list|add|update|autoupdate
dpkms housekeeping vacuum|reindex|compact|prune
dpkms session list [--all] [--principal <p>] | revoke <id> | revoke --principal <p>
```

### Web UI

```bash
ctxt ui open [--server <url> | --instance <name>] [--no-browser]
```

## REST endpoint map (from current spec)

Core routes:

- `GET /health`
- `POST /analyze`
- `POST /api/v1/pipelines/enqueue`
- `GET /jobs`
- `GET /jobs/{id}`
- `POST /jobs/{id}/retry`
- `POST /jobs/{id}/cancel`
- `GET /objects`
- `GET /objects/{id}`
- `PATCH /objects/{id}`
- `DELETE /objects/{id}`
- `GET /profiles`
- `GET /profiles/{name}`
- `POST /compose`
- `GET /registries`
- `GET /registries/{id}`
- `GET /entities`
- `GET /entities/{slug}`
- `GET /entities/{slug}/related`

Web UI sign-in routes (see [Sign in to the web UI](../workflows/web-ui-sign-in.md)):

- `POST /api/v1/ui/login-codes` (`read:ui`, API token only): single-use login code, 60 s
- `POST /ui/auth/session`: login code for the session cookie (same-origin, `X-Ctxt-CSRF: 1`)
- `GET /api/v1/whoami` (no scope; any valid key): who the caller is (`via`: `token`, `session` or `none`), its scopes and, for a session, the session
- `DELETE /api/v1/ui/session` (`signout:ui`, browser sessions only): sign the browser out

Importer routes (story-target contract):

- `GET /api/v1/importers`
- `POST /api/v1/importers/{source}/run`
- `GET /api/v1/importers/runs/{run_id}`

Reference: [`docs/api/api-rest.md`](https://github.com/ContextHelp/ContextHelp/blob/next/docs/api/api-rest.md)

## gRPC service map (from current spec)

- `AnalyzeService`
- `JobService`
- `ObjectService`
- `ProfileService`
- `CompositionService`
- `RegistryService`
- `EntityService`
- `SuggestionService` (optional)

Reference: [`docs/api/api-grpc.md`](https://github.com/ContextHelp/ContextHelp/blob/next/docs/api/api-grpc.md)

## Runtime-vs-story note

Some stories reference planned agent-native contracts (for example, `/query-schema` in `US-0037`). Use this page for currently documented command/API surfaces and treat story-target contracts as forward-looking unless implemented in runtime.

## Related stories

- Ingestion/jobs: `US-0001` to `US-0008`, `US-0300` to `US-0317`, `US-0039`, `US-0106`, `US-0113`
- Retrieval: `US-0016` to `US-0021`, `US-0051` to `US-0055`, `US-0061`
- Composition: `US-0022` to `US-0026`, `US-0056` to `US-0060`, `US-0040`
