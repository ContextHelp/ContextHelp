# AI Providers Environment Variables

API keys for the hosted LLM and vision providers, and the embedding
provider.

---

## API keys

Each key is looked up by its name in the active secrets store
(`secrets.backend`, set with `dpkms secret set <KEY>`) first, then in the
environment of the process that runs the step — usually `dpkms serve`.
When both hold a key, the secrets store wins. The provider factory
resolves the key once and hands it to the client, so the key that selects
a provider is the key it sends. **Never commit them to version control.**

| Env var | Used by |
|---------|---------|
| `OPENAI_API_KEY` | `openai` LLM, vision and summarization backends |
| `ANTHROPIC_API_KEY` | `anthropic` LLM, vision and summarization backends |
| `GEMINI_API_KEY` | `gemini` vision backend |
| `OPENROUTER_API_KEY` | `openrouter` vision backend |

```bash
OPENAI_API_KEY=sk-...
ANTHROPIC_API_KEY=sk-ant-...
```

**Security:** use secret management:
```bash
OPENAI_API_KEY=$(vault kv get -field=key secret/openai)
```

A key never selects a provider. `backend: auto` (the default) resolves to
a local backend only: the LLM to Ollama, vision to Ollama when it answers
and a vision model is configured, otherwise unavailable. A hosted backend
runs only when `providers.<role>.backend` (or a per-pipeline override in
`pipelines.overrides`) names it, so a key sitting in the environment sends
nothing anywhere until you opt in. A named hosted backend whose key does
not resolve is a configuration error naming the key; a named `ollama`
backend of `vision`, `llm` or `summarization` with no `model` is one too
(`providers.<role>.model`). `auto` never errors on either.

Vision `auto` needs the model to be installed: it must appear in
`ollama list` (`qwen2.5vl:7b` by default; `:latest` is implied for a bare
name). The check runs once per process, so restart `dpkms serve` after
pulling a model or starting Ollama.

Backend names are exact and case-sensitive: `Anthropic` is not
`anthropic`. `ctxt config validate` and `dpkms serve` reject an unknown
name and list the valid ones.

### Per-pipeline overrides

`pipelines.overrides.<pipeline>.providers.<role>` takes any role, `frames`
and `summarization` included, and is merged onto `providers.<role>` field
by field: a field the override leaves empty is inherited. A bare
`{backend: auto}` therefore keeps the base model and endpoint. The
exception is a backend change across the hosted/local line, or to a
different hosted backend (`ollama` to `anthropic`, `openai` to
`anthropic`, `anthropic` to `auto`): the override then drops the base's
`model`, `endpoint`, `language` and `num_ctx`, since values written for
one backend mean nothing to another. Settings that do not depend on the
backend (`prompt_template`, `timeout`, the frame selection keys) are
still inherited. Set `model` in the override when the new backend needs one, for
example `{backend: ollama, model: llama3.2}`. The merged config is
validated like the base: an override that leaves a pipeline's role
unavailable fails startup.

---

## Backend, model and endpoint

No env vars. Set them per provider kind (`llm`, `vision`, `ocr`,
`transcription`, `video`, `document`, `diarization`, `frames`,
`summarization`, `content`) in the config file, or
with `-c`:

```yaml
providers:
  llm:
    backend: auto                    # auto (= local ollama) | anthropic | openai | openai-compatible | ollama | stub
    model: llama3                    # local default; a hosted backend left on the built-in default uses its own
    endpoint: http://localhost:11434 # Ollama URL, or the openai-compatible server's API root
  vision:
    backend: auto                    # auto (= local ollama) | ollama | openai | anthropic | gemini | openrouter | stub
    model: qwen2.5vl:7b
    endpoint: http://localhost:11434
```

The built-in defaults `llama3` (LLM) and `qwen2.5vl:7b` (vision) are local
Ollama models. A hosted backend left on its built-in default model uses its
own. LLM: `claude-haiku-4-5-20251001` (Anthropic), `gpt-4o-mini` (OpenAI).
Vision: `gpt-4o` (OpenAI), `claude-3-5-sonnet-20241022` (Anthropic),
`gemini-2.0-flash` (Gemini), `google/gemini-2.0-flash-lite` (OpenRouter). Ollama
has no model default beyond config: an empty `model` is a configuration error
(the call fails with "model not configured") and vision `auto` is unavailable.

```bash
dpkms serve -c providers.llm.backend=ollama -c providers.llm.model=mistral
```

`openai-compatible` calls a server of your own that speaks the OpenAI chat
completions API, such as `mlx_lm.server`, llama.cpp's server or vLLM.
`endpoint` is its API root and `model` is the server's name for the model;
both are required, and the model is sent as written. The built-in
`endpoint` and `model` are Ollama's, so they do not count: startup fails
naming `providers.llm.endpoint` (or `providers.llm.model`) until the config
file, `-c` or the pipeline override that selects `openai-compatible` sets
it, even to the same value. `OPENAI_API_KEY` goes only to OpenAI, never
to this server. A server that wants a key gets the one
`providers.llm.api_key_env` names: the name of a secret, read from the
secrets store and then from the environment variable of that name, never
the key itself. Without it no key is sent. A key goes over `https`, or over
`http` to a loopback address; a call to any other `http` server is refused
before it is sent. The backend counts as local, and its
calls as free, when the endpoint's host is `localhost`, a loopback IP
address or a private IP address, written as an address; any other host
counts as hosted. A host given by name counts as hosted even when it
resolves to a private address (`http://nas.lan:11434`), unless
`providers.local_hosts` lists it (below), or write the IP address. The
name is not looked up.
A private address reached through a proxy (`HTTP_PROXY`/`HTTPS_PROXY`,
not excluded by `NO_PROXY`) counts as hosted, and a remote server's calls
(`openai-compatible` or `ollama`) are unpriced whatever the model is called.

Listing a host is a trust declaration, not a check: the name is trusted,
never resolved, so a listed name that points off your network still counts
local. Content then goes there with no further prompt: pipelines gated to
local providers run on it, the automatic upgrade re-derivation (the daemon
re-running pipelines after an upgrade) sends content to it unasked, and its
calls are free under `ctxt upgrade run --budget`, so the budget does not
bound what is spent there. Hosted backends (`openai`, `anthropic`, `gemini`,
`openrouter`) are never made local by this list. List only hosts you run.

`providers.local_hosts` lists host names you declare local: a docker
compose service (`http://ollama:11434`), a LAN name (`gpu.lan`). An
endpoint on one of them counts as a private address does, everywhere
locality is decided: pipeline gating (generative steps, local-only
rules), call cost (free) and `ctxt upgrade run --budget` (no catalog
price needed, not refused), for every role and the embedding step. An
entry matches the host exactly, case-insensitively and ignoring a trailing
dot; an entry with a leading dot matches every name under it (`.lan`
matches `gpu.lan`, not `lan`). No other wildcard, and no DNS lookup: what
the name resolves to is not checked. Like a private address, a listed host
that a proxy would carry the request to (not excluded by `NO_PROXY`)
counts as hosted. IP addresses (loopback and private ones are local
already), URLs, ports and wildcards (`*.lan`) are refused at startup,
naming the entry, as are a name ending in digits (`10.1`, which resolvers
read as an IP address) and a public suffix (`.com`, `.io`, `co.uk`), which
would declare every host under it local. Private-use names (`.lan`,
`.internal`, `.local`, `home.arpa`) are fine. No env var; set it in the
config file or with `-c`:

```yaml
providers:
  local_hosts:
    - ollama   # docker compose service
    - .lan     # every *.lan name
```

```bash
dpkms serve -c 'providers.local_hosts=[ollama, .lan]'
```

`ctxt upgrade run --budget USD` charges each model call the tokens it used
at the model catalog's price (the aim catalog cached under the XDG cache
dir): the `llm`, `vision`, `summarization` and `embedding` roles alike, a
vision call's image tokens as input tokens (`gemini` is priced under the
catalog's `google` provider). Local calls are free. A hosted reply that
reports no token usage is unpriced. With `--budget`, where each selected
pipeline's calls go is read from config (`providers.llm`,
`providers.vision`, `providers.summarization` and the pipeline overrides;
for the embedding step, each populating embedding model's registry entry
with config, `-c` and env over it; no provider is built or probed,
`--dry-run` included). A `vision` role on `auto` is read as the Ollama
model it names at its configured `endpoint` (the built-in one is local);
with an `endpoint` off this machine and network that is a remote Ollama
server, unpriced. When one of them is
a hosted model, the catalog is fetched once, before the run, if it is
missing or stale; `--dry-run` fetches too, and writes the cache. A
selection that stays local fetches nothing. `--offline` fetches nothing:
a fresh cache is used as it is, without a warning; a missing or stale one
is warned about, as is a failed fetch, and the check runs on what is
cached. When a hosted model is not in a fresh cache, the catalog is
fetched once more, forced, in case the model is newer than the cache.

A run whose selected objects' pipelines would call an unpriced model (a
hosted model the catalog does not list, a remote `openai-compatible` or
`ollama` server, in any role) is refused before anything runs, `--dry-run` included,
naming each role, model and pipeline with the steps that call it. When the
catalog could not be fetched (`--offline`, or the fetch failed) the
refusal exits 70 (`PREREQUISITE`): run again once it can be. Otherwise it
exits 2 (`USAGE`): use a model the catalog prices, a local backend, or
drop `--budget`. This covers the embedding step: an embedding model on a
remote Ollama server (its registry entry's endpoint, or the one config,
`-c` or `CTXT_EMBEDDING_ENDPOINT` set over it, off this machine and
network) makes `--budget` refuse every selection whose pipelines embed.
Point it at a local endpoint (an SSH tunnel on loopback, see below), list
its host in `providers.local_hosts` when it is on your network, or drop
`--budget`. A call that still turns out unpriced stops the run at
that object, which is left as stored. Without `--budget` an unpriced model
is logged once per run and its calls are not counted.

An installed step (`dpkms pipeline step install`, inserted with
`insert_steps`) runs out of process and reports no provider, so what it
costs cannot be known: a `--budget` run whose selected pipelines would run
one is refused before anything runs, `--dry-run` included, exit 2
(`USAGE`), naming the step and pipeline. Drop `--budget` to run it.
Without `--budget` nothing changes.

The hosted `openai` and `anthropic` backends call their own API host: an
`endpoint` set for them would be ignored, so startup refuses it, naming
`providers.llm.endpoint`. Use `openai-compatible` for a server of your own.
LLM backends do not follow redirects: a 3xx answer fails the call.

```yaml
providers:
  llm:
    backend: openai-compatible
    endpoint: http://127.0.0.1:8080/v1   # mlx_lm.server --port 8080
    model: mlx-community/Qwen3-4B-Instruct-2507-4bit
    # api_key_env: MY_SERVER_KEY         # only for a server that wants a key
```

### Content

`providers.content` is the model `ctxt content` writes with: named types, free instructions and templates (`POST /api/v1/content` and the MCP `content` tool). It is a role beside `llm`, `vision` and `embedding`, built by the same factory with the same backends (`auto`, `ollama`, `openai`, `openai-compatible`, `anthropic`, `stub`), key handling and timeout. Unset (no `backend`, `model`, `endpoint` or `api_key_env`), content generation uses `providers.llm`. A per-pipeline override never applies: the role is not a pipeline step.

```yaml
providers:
  llm:                      # pipeline steps, unchanged
    backend: ollama
    model: llama3
  content:                  # generation; omit to reuse llm
    backend: anthropic
    model: <model id>
    api_key_env: ANTHROPIC_API_KEY   # only openai-compatible reads it; hosted backends use their own key
    timeout: 10m
    context_chars: 60000    # source text packed into one call, in characters (default 60000)
    egress:
      allow_classes: []     # classes sent to a hosted backend despite the default drop
      allow_encrypted: false
```

A backend is hosted when it is `openai` or `anthropic`, or an `ollama` or `openai-compatible` endpoint that is not loopback, not on the private network and not in `providers.local_hosts` (the rule that decides locality everywhere else). A hosted backend is never sent objects of the `personal` class (an object, or any part of one) or encrypted objects: they are left out and counted in the `dropped` count of the result. `egress.allow_classes: [personal]` sends the personal ones and `egress.allow_encrypted: true` sends encrypted objects, decrypted; each lifts only its own drop, and both default to nothing. `egress` has no effect on a local backend, which sees everything the calling key can read. A class name that is malformed is refused at startup. With the `stub` backend the role is unavailable. When the role is unavailable, or its model cannot be reached or fails, a named type lists its sources instead and says so (`degraded`, with the reason); an instruction or a template fails, exit 70 when the model cannot be reached or is unavailable.

```bash
dpkms serve -c providers.content.backend=ollama -c providers.content.model=llama3.1
```

### Suggest

`providers.suggest` decides whether capture suggestions (`POST /api/v1/suggest/tags` and `/suggest/mentions`) may send draft text to the `providers.llm` model. Suggest has no model of its own.

```yaml
providers:
  suggest:
    allow_hosted: false   # default
```

Locality follows the rule described under Content above. A local backend is asked by default; this includes an unset or `auto` backend, which is Ollama at `providers.llm.endpoint`, as long as that endpoint is local. A hosted backend is asked only with `allow_hosted: true`. Without it, a hosted `providers.llm` gives suggestions from existing tags and entities only. Only the owner's requests reach the model, and the server redacts secret shapes from the draft first. Each `POST` answer reports `"model": "none"|"local"|"hosted"`, the model its draft was sent to. Each `GET` answer reports the model a `POST` from the same caller would use. A `GET` calls no model. The same flag covers the embedder related and seen-before use on draft content (the default embedding model): a hosted one is used on drafts only with `allow_hosted: true`, and every suggest answer reports it as `"embedding": "none"|"local"|"hosted"`. Hosted calls are billed to the operator's provider key, and the server keeps no daily cap: at most 1 model call per suggest `POST` and 1 embed per related `POST`. A user's opt-in is the client's to ask; the server checks only the owner's key and this flag. The bytes sent per call are listed in [the REST reference](../api/api-rest.md#suggestions).

```bash
dpkms serve -c providers.suggest.allow_hosted=true
```

### Frames

`providers.frames` selects the video frames a pipeline looks at. Scene
detection picks frames at visual cuts; the rate bounds shape the result.
No two frames are closer than `1/max_fps` seconds, and none further apart
than `1/min_fps` seconds (gaps are filled with evenly spaced frames).
Without scene detection, frames are evenly spaced at `min_fps`, or at
`max_fps` when `min_fps` is unset.

`max_frames` caps the result and wins over `min_fps`: a longer plan is
thinned to at most one frame per 1/`max_frames` of the video's length (a
scene cut wins its slot over a filler frame; the first slot keeps the frame
at 0), so a long video is sampled across its whole length and stays
bounded. Frames are scaled down to `max_dimension` pixels on the longest
side; `-1` turns scaling off. Each bound takes its default on its own:
setting only `max_fps` keeps the default `min_fps`, unless the default
would contradict it (a `max_fps` at or below 0.1 leaves `min_fps` unset,
and a `min_fps` at or above 1 leaves `max_fps` unset).

```yaml
providers:
  frames:
    backend: auto          # auto | ffmpeg | stub
    min_fps: 0.1           # default 0.1
    max_fps: 1             # default 1
    scene_detection: true  # default true
    scene_threshold: 0.3   # 0..1; 0 = backend default
    max_frames: 200        # default 200, at most 10000
    max_dimension: 1280    # default 1280, at most 16384; -1 = no scaling
```

`scene_threshold` is relative to the backend's own change score: the same
value can select different frames on different backends. Rates must be 0
(unset) or in (0, 1000], and `min_fps` and `max_fps` must leave a valid
spacing (`min_fps: 0.3` with `max_fps: 0.3` does not). `dpkms config
validate` checks the block.

`ffmpeg` is the local default. With `auto` and no ffmpeg installed, frames
are unavailable: `video.full` is not registered and answers `422
PIPELINE_NOT_FOUND` with the install hint, never placeholder frames. A
named `ffmpeg` that is missing is a configuration error at startup. Media
paths must be
absolute. A video with only cover art has no frames, and an unusable
duration in the file header fails the job without retries.

Extracted frames and the audio track of a video go to a scratch
directory, never beside the source. It is `ctxt/scratch` under your
cache directory: `$XDG_CACHE_HOME` or `~/.cache` on Linux,
`$XDG_CACHE_HOME` or `~/Library/Caches` on macOS, `%LOCALAPPDATA%` on
Windows. It is never under a shared temp dir.

The pipeline run removes its scratch files when it ends, on success and
on failure; a pipeline that hops to another pipeline cleans up after
each run. When the worker starts it also removes scratch older than a
day, left by a killed run.

On Linux and macOS the scratch root must be a plain directory (not a
symlink) owned by you. A root of yours with looser permissions is
tightened to `0700`. Anything else is refused with a message saying
what to fix, and the job fails without retries. The sweep skips entries
that are not plain directories. Windows reports no usable mode bits, so
the per-user `%LOCALAPPDATA%` permissions are the protection there.

### Summarization

`providers.summarization` produces summaries from a transcript or text.
`auto` and `ollama` use a local Ollama chat model; no model is built in, so
set `model`: without one, summarizing fails with "no model configured".
`openai` and `anthropic` run only when named here. An unknown backend is a
config error.

`openai-compatible` summarizes on a server of your own that speaks the
OpenAI chat completions API, as the `llm` backend of that name does:
`endpoint` (its API root) and `model` (the server's name for the model)
are both required, or startup fails naming
`providers.summarization.endpoint` or `providers.summarization.model`.
`OPENAI_API_KEY` never goes to it; a server that wants a key gets the one
`providers.summarization.api_key_env` names (a secret's name, read from the
secrets store and then the environment), and startup fails when that
name resolves to nothing. `api_key_env` on any other summarization backend
is refused. Locality, cost and `--budget` treat it as the `llm` role's
`openai-compatible`: local and free on this machine or its private
network, unpriced anywhere else. `num_ctx` is Ollama's and is not sent.

The hosted `openai` and `anthropic` summarization backends call their own
API host: an `endpoint` set for them would be ignored, sending the text and
the hosted key to the vendor, so startup refuses it, naming
`providers.summarization.endpoint` (and the pipeline, for a per-pipeline
override). Use `openai-compatible` for a server of your own.

```yaml
providers:
  summarization:
    backend: auto          # auto | ollama | openai | anthropic | openai-compatible | stub
    model: ""              # required for ollama and openai-compatible; hosted backends have defaults
    endpoint: http://localhost:11434
    num_ctx: 0             # Ollama context window in tokens; 0 = the model's
    prompt_template: ""    # empty = built-in prompt per medium
    # api_key_env: MY_SERVER_KEY   # openai-compatible only, for a server that wants a key
```

Ollama's default context window is small and truncates a long transcript
from the front; set `num_ctx` to fit the transcripts you summarize. The
built-in prompts put their instructions after the text for the same reason.

The summary is written in the document's language. The prompt detects the
language of the text (English, French, Spanish, German, Italian, Arabic or
Portuguese) and asks for "the summary in French, the language of the text".
A text in another language, or too short to tell, gets no language
instruction. `.Language` holds that language, so a custom template sees it
too. The graph extraction and tagging steps do the same for their
summaries, topics and tags.

`prompt_template` is a Go `text/template` with `.Text`, `.Medium`
(`meeting`, `video`, `audio` or empty) and `.Language` (the detected
language, empty when none). It must place the
text with a plain `{{.Text}}` outside any `if`, `range` or `with`, and it
is run for every medium and language. `dpkms config validate` and `ctxt config
validate` reject a template that fails either check. A bad template that
is not validated first makes every summary fail with the template error;
nothing falls back to the built-in prompt.

### Call timeout

Each call to a model of the `llm`, `vision` and `summarization` roles has
one deadline: the whole call, from connecting to the last byte of the
reply. It is the only bound; there is no separate connect timeout. The
default is 10 minutes. A slow local model, a reasoning model above all,
can need more; set `timeout` on the role, a Go duration from `1s` to `2h`:

```yaml
jobs:
  stale_timeout: 2h  # must exceed every timeout below (default 30m)
providers:
  llm:
    timeout: 30m     # default 10m
  vision:
    timeout: 15m
  summarization:
    timeout: 45m
pipelines:
  overrides:
    video.full:
      providers:
        summarization:
          timeout: 1h  # this pipeline's long transcripts only
```

An ingest job holds no lease heartbeat: `jobs.stale_timeout` (default 30m)
is how long a running job may stay silent before it is requeued, so a
call that runs that long would let the same job run twice. Every
`providers.<role>.timeout`, every pipeline override's `timeout` and every
per-job `--llm-timeout` / `llm_timeout` must therefore be less than
`jobs.stale_timeout`. Config validation and the server refuse a value at
or past it, naming both settings; raise `jobs.stale_timeout` first, as
above, to allow a longer call. A `ctxt upgrade run` runs in the CLI
process, not as a job, and is not subject to the limit.

To size it, divide the most output tokens a call can produce by the rate
your model generates at, then add headroom:

```
timeout ≈ (max output tokens, thinking tokens included) ÷ observed tokens/s × 1.5
```

Thinking tokens count: a reasoning model writes them before the answer,
and the call is not done until the answer is. Measure the rate on your
own machine with the model you configured: `ollama run <model> --verbose`
prints `eval rate` (tokens/s) after each reply, and `mlx_lm.generate`
prints `Generation: … tokens-per-sec`. Prompt processing takes time too
(Ollama's `prompt eval rate`): for a long transcript or a large image,
add the prompt tokens divided by that rate. For example, a model that
thinks for up to 6000 tokens and answers in 1500, at 12 tokens/s, needs
about 625 s; with headroom, `timeout: 16m`.

A call that runs out of its deadline fails with `call timed out after
<timeout>`, naming the setting to raise. A timeout is not a fix for a
model that never answers: past `2h`, config validation refuses the value.
A value with no unit (`600`) is nanoseconds and is refused; write `600s`
or `10m`. `timeout` on any other role is refused. `dpkms config validate`
and `ctxt config validate` check every `timeout`, overrides included.

`ctxt upgrade run --llm-timeout <duration>` sets the deadline of every
`llm`, `vision` and `summarization` call of that run, over
`providers.<role>.timeout` and the pipeline overrides; same range.
`ctxt analyze --llm-timeout <duration>` and `ctxt capture --llm-timeout
<duration>` do the same for the one job they enqueue (`llm_timeout` on
`POST /api/v1/analyze`); same range, and the server refuses a value
outside it from any client. The bound is stored on the job, so a retry
keeps it; the child jobs a fan-out creates (feed items, container
members) do not inherit it, as with the other per-job fields. `capture --inbox` and `--raw` refuse the flag (the server
refuses `raw: true` with `llm_timeout` too): no model call runs until
triage, and a raw capture runs none.
Precedence, highest first: `--llm-timeout`, the pipeline override's
`timeout`, `providers.<role>.timeout`, the 10m default. `vision` and
Ollama `summarization` calls default to 10m too, and are set the same
way through `providers.vision.timeout` and `providers.summarization.timeout`.

The hosted `anthropic` backend's client gives a call at most 10 minutes
whatever the timeout says; a shorter timeout applies. Embedding calls
are not bounded by this setting. A job a pod runs is also bounded by the
pod's maximum run time; the job's own `--llm-timeout` travels in the job
the pod receives and applies there too.

---

## Embedding provider

Semantic and hybrid search (`ctxt find`), ingest, and re-embedding
(`ctxt embeddings migrate`, run by dpkms) use one embedding provider. Set
it once in config, and override it for a single run without editing
config.

`ctxt find` sends its query to dpkms, which embeds it with the settings
where `dpkms serve` runs (its `dpkms.yaml` and environment). ctxt's own
settings reach only the `ctxt embeddings` commands and `ctxt find --graph`.

This section is the settings reference. To turn semantic search on, see
[Turn on semantic search](../manual/workflows/semantic-search.md); to
switch or retire models, see
[Operate embedding models](../manual/operations/embeddings.md).

### Configure it

In `ctxt.yaml` / `dpkms.yaml`:

```yaml
providers:
  embedding:
    backend: ollama                  # ollama | stub
    model: snowflake-arctic-embed2
    endpoint: http://localhost:11434
    api_key_env: ""                  # NAME of the env var holding a key, never the key
    dimension: 1024                  # optional, informational; register measures it
```

Every field is optional. Unset fields fall back to `ollama`,
`nomic-embed-text` and `http://localhost:11434`. `dimension` is shown by
`ctxt embeddings provider` only: `ctxt embeddings register` always
measures the dimension from the provider, and checks it only against
`--dimension`.

### Question prefix

Some models expect a short text in front of a question, and none in front of
a document. For a model listed here ctxt embeds the whole question behind
that text (`find` in vector and hybrid mode, and MCP `search`):

| Model | In front of each question |
|---|---|
| `qwen3-embedding`, any tag or registry path, also as `Qwen3-Embedding-0.6B`, `-4B`, `-8B` and their `-GGUF` files | `Instruct: Given a web search query, retrieve relevant passages that answer the query`, a newline, then `Query:` |

Any other model is sent the question's content words: common English
stopwords and tokens under three characters are left out. Stored content is
embedded without a prefix, so adding or changing one needs no re-embedding.
Drafts looked up by likeness (related content) are documents and get none.

`nomic-embed-text` asks for one prefix on questions and another on documents.
ctxt adds neither: stored vectors would have to be made again.

Give a model a prefix where `dpkms serve` reads its config. A listed model is
embedded the whole question. Name it as you configure it, with or without tag
and registry path (`hf.co/org/name:Q4`, `org/name`, `name`), in any case; the
fullest name that matches wins:

```yaml
providers:
  embedding:
    query_prefixes:
      - model: snowflake-arctic-embed2
        prefix: "query: "            # as its model card gives it
      - model: my-embedder
        prefix: ""                   # whole question, nothing before it
```

### Override it for one run

Each setting is resolved on its own, highest first:

| Layer | Example |
|-------|---------|
| Flag (on `find --graph`, `embeddings provider`, `embeddings register`) | `--embedding-provider`, `--embedding-model`, `--embedding-endpoint` |
| Environment | `CTXT_EMBEDDING_PROVIDER`, `CTXT_EMBEDDING_MODEL`, `CTXT_EMBEDDING_ENDPOINT`, `CTXT_EMBEDDING_API_KEY_ENV` |
| `-c` override | `-c providers.embedding.model=snowflake-arctic-embed2` |
| Registered model | the model's endpoint and `api_key_env`, when a command targets a `model_id` |
| Config file | `providers.embedding` |
| Built-in default | `ollama`, `nomic-embed-text`, `http://localhost:11434` |

Overriding one setting keeps the others: `--embedding-endpoint` alone
still uses the model from env or config. The environment outranks `-c`
for these settings.

```bash
ctxt embeddings provider --embedding-model snowflake-arctic-embed2
CTXT_EMBEDDING_MODEL=snowflake-arctic-embed2 ctxt embeddings provider
ctxt embeddings provider -c providers.embedding.model=snowflake-arctic-embed2
```

### Use a remote Ollama for one run

Forward a local port to the remote machine's Ollama (port 11434), for
example with an SSH tunnel on local port 11555, then point the run at it:

```bash
ctxt find "onboarding" --graph --embedding-endpoint http://127.0.0.1:11555
CTXT_EMBEDDING_ENDPOINT=http://127.0.0.1:11555 dpkms serve   # ingest, embeddings migrate, find queries
```

The remote Ollama must have the model pulled.

### Check what a command will use

`ctxt embeddings provider` prints the resolved settings and the layer each
came from. It accepts the same flags, env and `-c` as the commands above,
and never prints a key value. With the config above and an endpoint flag:

```bash
ctxt embeddings provider
ctxt embeddings provider --embedding-endpoint http://127.0.0.1:11555 --format json
```

```json
{
  "model_id": "",
  "backend": "ollama",
  "model": "snowflake-arctic-embed2",
  "endpoint": "http://127.0.0.1:11555",
  "api_key_env": "",
  "dimension": 1024,
  "sources": {
    "api_key_env": "default",
    "backend": "config",
    "dimension": "config",
    "endpoint": "flag",
    "model": "config"
  },
  "fixed": []
}
```

Pass a registered `model_id` to see how a command targeting that model
resolves it, including the model's own registry settings:

```bash
ctxt embeddings provider ollama-snowflake-arctic-embed2@2026-09-26
```

A registered model's backend, model and dimension are fixed by its
registry entry and shown as "fixed by registry" (and listed under `fixed`
in JSON): its stored vectors came from that model. Flags, env and `-c` can still change its endpoint and
`api_key_env`, for example to reach it through a tunnel, but a value that
would change its backend, model or dimension fails the command
(`ctxt find --graph` answers from full-text search with a `provider_error`
notice instead).

`dpkms serve` prints the resolved provider at startup.

---

## Examples

### Hosted LLM (Anthropic)
```bash
ANTHROPIC_API_KEY=sk-ant-...
dpkms serve -c providers.llm.backend=anthropic
```

### Local only (Ollama)
```bash
dpkms serve -c providers.llm.backend=ollama -c providers.llm.model=mistral
```

---

## Related

- [../manual/workflows/semantic-search.md](../manual/workflows/semantic-search.md) — Turn on semantic search
- [../manual/operations/embeddings.md](../manual/operations/embeddings.md) — Operate embedding models
- [../ctxt/pipelines.md](../ctxt/pipelines.md) — Pipeline AI integration
