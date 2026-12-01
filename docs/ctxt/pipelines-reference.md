# Pipelines Reference

This document provides a complete specification for all built-in pipelines in ContextHelp, rewritten to incorporate the new **Mentions Layer**, **Entity Registry Integration**, and **Mention Extraction & Resolution** across all modalities. Pipelines transform raw inputs into structured bookmarks using deterministic task sequences, registry alignment, mention resolution, and asynchronous job execution under the ingestion system.

Pipelines share the unified `Pipeline` interface and the `PipelineContext`, which includes access to registries, configuration snapshots, semantic metadata layers (tags, hints, mentions), and entity-resolution services.

A pipeline never writes a bookmark directly. It emits structured output only through the job system upon completion. Inserted steps (`pipelines.overrides.<pipeline>.insert_steps`: built-in steps, or steps installed with `dpkms pipeline step install`) extend a pipeline without modifying core pipeline logic. There is no plugin system ([ADR-078](../decisions/ADR-078-no-plugin-system.md)).

---

## Conceptual Flow

```mermaid
flowchart TD
    A[Raw Input] --> B[Inference Layer]
    B --> C[Create Job Record]
    C --> D[Pipeline Engine]
    D --> E1[Normalize]
    E1 --> E2[Task Sequence]
    E2 --> M1[Mention Extraction]
    M1 --> M2[Mention Resolution<br>via Entity Registry]
    M2 --> T1[Tag Generation]
    T1 --> R1[Registry Alignment<br>(taxonomy, weights, entities)]
    R1 --> P1[Extra Steps<br>(optional post-step work)]
    P1 --> BKM[Bookmark Construction]
    BKM --> ST[Local Storage]
```

The mention stages (`M1 → M2`) are mandatory for all pipelines unless explicitly disabled.

Inserted steps run **where `insert_steps` places them**: before or after a named step, or appended after the built-in stages (`pipelines.overrides.<pipeline>.insert_steps`, see [Add a custom step](../manual/admin-extensibility/custom-steps.md)).

---

## Pipeline Taxonomy

Pipelines are grouped by modality:

- `text.*`
- `url.*`
- `image.*`
- `audio.*`
- `video.*`
- `feed.*` (standardized)
- `custom.*` (operator-defined, `dpkms pipeline create`)

Each pipeline defines:

- ordered tasks
- mention extraction and mention resolution phases
- registry alignment logic
- extra steps
- job execution model
- structured output fields
- optional background job emissions
- optional refresh-driven re-execution behavior

---

## Mention Integration in Pipelines

All pipelines incorporate two semantic phases:

### Mention Extraction

- Scans content for `@identifier` syntax
- Parses mention tokens according to the Mentions Spec (`mentions.md`)
- Produces raw mention slugs
- With a model (`entity_extractor` v4), also reads named entities as `{ns, name as written, type}` items: the step derives each slug (`<ns>/<name folded and dashed>`) and records the name as written, with the language of its passage, on the mention's `entity_mention` graph node. An older reply of whole `@namespace.slug` tokens still reads and records no name
- The namespace is one of `person`, `org`, `place`, `event`, `work`, `product`, `project`, `concept`. The prompt defines each, and when the type the model gave says what the thing is (a city, a river, a war, a document, a company) the step puts it in that namespace, so one real-world thing is one namespace in every document. A date, a year, a century or an amount is no entity. One malformed item in the model's list costs only itself
- `doc_language` runs just before it and stores the document's language in `metadata.doc_language` (a doclang code, absent when the language is unknown, short or mixed). It is not `metadata.language`, which names a programming language

### Mention Resolution

- Attempts to resolve slugs against:
  - local entity registry
  - remote registries
  - user-defined local concepts
- Unresolved mentions become **local entities** owned by the user
- The names the mentions were written in become **labels** of their entities (`entity_labels`: language, label, match key, the object that carried it). Two entities of one namespace that carry a label with the same match key (case, accents and punctuation folded) are merged, unless the homonym guard holds them back: the younger becomes a redirect to the older (`merged_into`), keeping its row, slug and edges. Names that differ across languages are matched by the semantic merge (`ctxt entity merge --auto --semantic`). See [entity labels and merge](../operations/runbooks/entity-labels-and-merge.md)

### Claim Extraction

`text.short` and `text.long` also run `claim_extractor` right after entity resolution. With a model it reads the whole text in windows of about 3000 characters (at most 8 windows and 40 claims per object) and keeps each statement together with the verbatim passage that states it, the passage's offsets in the text, its language, kind and date. A statement whose passage is not in the text is dropped; the offsets are found by code. Without a model the step does nothing. The result is `claim` graph nodes; see [Claim nodes](schema-object.md#claim-nodes) and `ctxt claim list`.

### Mention Rules

- Mentions do **not** affect tag generation
- Mentions do **not** become hints
- Mentions create **entity→bookmark** graph edges
- Mentions populate the bookmark’s `mentions[]` field
- Mentions are always stored in canonical slug form

```mermaid
flowchart LR
    A[Raw Text / Metadata] --> MX[Mention Extraction]
    MX --> MR[Mention Resolution]
    MR --> O[Structured Bookmark Fields]
```

---

# 1. Text Pipelines

## text.short

Processes short-form content such as notes, fragments, or prompts.

**Tasks**

- NormalizeText
- InferIntent
- ExtractKeywords
- GenerateShortSummary
- MentionExtraction
- MentionResolution
- ClaimExtraction (with a model)
- TagGeneration (light heuristic, independent of mentions)
- ApplyWeights

**Outputs**

- concise summary
- lightweight tags
- quoted claims (with a model)
- mentions resolved to entities
- local-entity stubs

**Registry Influence**

- entity resolution
- canonical mapping of domain concepts

**Job Model**

Single-step job unless refinement is configured.

**Extra Steps**

Extra steps may extend output (e.g., track note metadata, inject custom semantic passes).

---

## text.long

Processes long-form documents such as articles, transcripts, and multi-paragraph text.

**Tasks**

- NormalizeText
- SegmentSections
- GenerateStructuredSummary
- TopicExtraction
- MentionExtraction
- MentionResolution
- ClaimExtraction (with a model)
- TagGeneration
- Weighting + Polarity
- DecisionExtraction (optional)

**Outputs**

- hierarchical summaries
- semantic topic graph
- full mention list
- quoted claims with their offsets (with a model)
- resolved entities
- backlinks into the knowledge graph

**Background Jobs**

- refinement
- clustering
- related-content lookups
- entity-anchored linking

**Extra Steps**

May append additional analyses (citations, semantic diffs, etc.).

---

# 2. URL Pipelines

## url.generic

Processes general webpages.

**Tasks**

- NormalizeURL
- FetchHTML
- ExtractMetadata
- ConvertToMarkdown
- SummarizeMarkdown
- MentionExtraction (markdown + metadata)
- MentionResolution
- ExtractTopics
- GenerateTags
- ApplyWeights

**Outputs**

- markdown content
- metadata
- resolved mentions

**Background Jobs**

- multi-pass analysis
- deeper segmentation

**Refresh Behavior**

May be re-run by a scheduled refresh job when configured.

---

## url.github.repo

Processes a GitHub repository URL through the GitHub REST API (no HTML scrape).

**Selector**: URL matches `https://github.com/<owner>/<repo>` (optional trailing slash, no sub-path, no `.git` suffix)

**Steps**

- github_repo_fetcher
- github_repo_mapper
- sectioner
- tagger
- doc_language
- entity_extractor
- entity_resolver
- dependency_enricher
- embedding

`github_repo_fetcher` reads the repository record and the README (capped at 64 KiB) through the extraction core. `github_repo_mapper` maps the snapshot onto the object.

**Outputs**

- Type `repo`, subtype `github`; `source` is the canonical repository URL.
- Text: `# owner/repo`, description, topics and the distilled README. Distilling keeps headings, prose, lists, tables and code, and turns HTML into its text (`<h1>`..`<h6>` become Markdown headings, `<pre>` a code block). It drops images, badges, unused link reference definitions, and the sections titled sponsor, sponsors, backers, supporters, community, license, contributing, contributors, star history, stargazers, acknowledgements, code of conduct, `support`, `support us`, `support the project`, `support this project`, `support development` or `support <repo name>`, plus sections left empty. A level-1 title that opens the README is never dropped.
- Metadata: `forge` (`github`), `forge_id` (`owner/repo`, GitHub's casing), `repo_url`, `owner`, `name`, `description`, `language`, `topics`, `license` (SPDX id), `homepage`, `stars`, `forks`, `open_issues`, `archived`, `is_fork`, `default_branch`, `created_at`, `updated_at`, `pushed_at` (RFC 3339), `releases` (when fetched).
- Tags (source `github`, kept by `tagger`): `lang:<language>`, each topic, and `archived` for an archived repository.

**Deduplication**

One object per repository. The content hash is taken over `forge` + `forge_id` and the canonical source, not over the text, so submitting the same repository again (any URL spelling, any later star count) reinforces the existing object instead of creating another.

**Errors**

Not found, unauthorized and forbidden responses fail the job without retry. Rate limits (primary and secondary, `Retry-After` honoured up to `github.max_wait`) and server errors are retried by the job system. There is no HTML fallback.

**Configuration**

`github.api_url`, `github.credential`, `github.max_wait` and `github.accounts[]`: see [Configuration and permissions](../manual/reference/config-and-permissions.md#call-the-github-api).

---

## url.github.profile

Processes GitHub user or organization profile pages.

**Selector**: URL matches `https://github.com/<username>` (single path segment, no repo subpath)

**Steps**

- url_fetcher
- content_type_router
- html_cleaner
- typedetector
- textcleaner
- sectioner
- tagger
- doc_language
- entity_extractor
- entity_resolver
- embedding

**Outputs**

- profile summary and bio
- organization or user type
- tags derived from profile content
- entity links

---

## url.github.starred

Processes items from a GitHub starred repository list.

**Selector**: Content test — payload contains `github.com` and `Source: starred` (e.g. from `ctxt import github`)

**Priority**: `-1` (runs before generic text-length selectors)

**Steps**

- url_fetcher
- content_type_router
- html_cleaner
- typedetector
- textcleaner
- sectioner
- tagger
- doc_language
- entity_extractor
- entity_resolver
- dependency_enricher
- embedding

**Outputs**

- repository metadata
- dependency graph entries
- engineering tags

---

## url.repo

Processes repositories from GitHub/GitLab/etc.

**Tasks**

- NormalizeURL
- DetectRepoPlatform
- FetchRepoMetadata
- FetchREADME
- AnalyzeREADME
- MentionExtraction
- MentionResolution
- ExtractTopics
- TagDomain
- WeightSignals

**Outputs**

- repo metadata
- engineering tags
- resolved API/library mentions

**Background Jobs**

- contributor graph
- dependency analysis

**Extra Steps**

Extra steps may extend repo intelligence (e.g., CVE scanning, version tracking).

---

# 3. Image Pipelines

## image.landing

Processes landing page screenshots.

**Tasks**

- DetectLayoutRegions
- OCRText
- AssessContrast + Typography
- EvaluateHierarchy
- GenerateUXTags
- MentionExtraction
- MentionResolution
- ProduceDecisions

**Outputs**

- UX assessments
- text-based mentions
- entity-linked UI concepts

---

## image.ui

Processes UI component screenshots.

**Tasks**

- ComponentDetection
- ComponentClassification
- MentionExtraction
- MentionResolution
- TagGeneration
- HeuristicWeights

**Outputs**

- UI component metadata
- UI taxonomy tags
- resolved design-system entities

---

## image.ocr

Extracts text then delegates to text pipeline.

**Tasks**

- OCRPass
- LanguageDetection
- MentionExtraction
- MentionResolution
- AutoSelectTextPipeline

**Job Model**

Two-step (OCR → text pipeline).

---

# 4. Audio Pipelines

## audio.transcript

Converts audio into transcripts then long-text enrichment.

**Tasks**

- AudioNormalization
- SpeechToText
- TranscriptCleanup
- MentionExtraction
- MentionResolution
- LongTextPipelineDelegation

**Outputs**

- transcript
- resolved mentions

---

# 5. Video Pipelines

## video.youtube

Processes YouTube videos.

**Tasks**

- FetchYouTubeMetadata
- FetchTranscript
- SummarizeTranscript
- MentionExtraction
- MentionResolution
- SegmentTopics
- GenerateTags

**Outputs**

- transcript
- mentions
- topic timeline

---

## video.local

Processes local videos.

**Tasks**

- ExtractAudio
- SpeechToText
- FrameSampling
- SceneDetection
- OCR on frames
- MentionExtraction
- MentionResolution
- TagGeneration

**Outputs**

- transcript
- scenes
- unified mention list

---

# 6. Feed Pipelines (Standardized)

Feed pipelines use the canonical namespace:

- `feed.fetch`
- `feed.parse`
- `feed.ingest_items`

These pipelines follow the same rules as built-in pipelines.

## feed.fetch

Fetches the raw feed document (RSS/Atom/JSONFeed).

**Tasks**

- NormalizeURL
- FetchFeed
- Basic Feed Validation

**Outputs**

- raw feed document

---

## feed.parse

Parses feed XML/JSON into metadata + item definitions.

**Tasks**

- DetectFeedType
- ParseFeedDocument
- ExtractFeedMetadata
- ExtractItemList

**Outputs**

- feed metadata
- unprocessed feed items

---

## feed.ingest_items

Emits ingestion jobs for new feed items.

**Tasks**

- DetectNewGUIDs
- EmitItemJobs
- AttachRefreshRules

**Benefit**

Allows auto-fetching content through refresh without core changes.

---

# 7. Custom Pipelines

Custom pipelines follow all standard rules:

**Requirements**

- MentionExtraction + MentionResolution (unless disabled)
- registry alignment
- deterministic task sequence
- structured output
- lifecycle managed with `dpkms pipeline create|archive|unarchive|remove`

**Examples**

- price.monitor
- doc.diff
- telemetry.enrich

---

# Mention-Aware Pipeline Comparison Matrix

| Pipeline | Mentions | Tags | Decisions | Background Jobs | Registry-Aware | Extra Steps | Multi-Step Job |
|---------|----------|------|-----------|------------------|----------------|--------------|----------------|
| text.short | ✓ | ✓ | (opt.) | – | ✓ | ✓ | 1-step |
| text.long | ✓✓ | ✓✓ | ✓ | ✓ | ✓ | ✓ | multi-step |
| url.generic | ✓ | ✓ | (opt.) | ✓ | ✓ | ✓ | multi-step |
| url.github.repo | ✓ | ✓✓ | – | – | ✓ | ✓ | multi-step |
| url.github.profile | ✓ | ✓ | – | – | ✓ | ✓ | multi-step |
| url.github.starred | ✓ | ✓✓ | – | ✓ | ✓ | ✓ | multi-step |
| url.repo | ✓✓ | ✓✓ | ✓ | ✓ | ✓ | ✓ | multi-step |
| image.landing | ✓ | ✓✓ | ✓✓ | ✓ | ✓ | ✓ | multi-step |
| image.ui | ✓ | ✓✓ | ✓ | ✓ | ✓ | ✓ | multi-step |
| image.ocr | ✓ | via text | – | – | ✓ | ✓ | 2-step |
| audio.transcript | ✓ | via text | – | ✓ | ✓ | ✓ | 2-step |
| video.youtube | ✓ | ✓ | – | ✓✓ | ✓ | ✓ | multi-step |
| video.local | ✓✓ | ✓ | – | ✓✓ | ✓ | ✓ | multi-step |
| feed.fetch | – | – | – | – | – | ✓ | 1-step |
| feed.parse | – | – | – | – | – | ✓ | 1-step |
| feed.ingest_items | – | – | – | ✓ | – | ✓ | multi-step |

---

# Pipeline Selection Logic

Pipeline inference considers:

- modality of input
- explicit user override
- agent restrictions
- content cues

Mentions do not influence inference.

---

# Summary

This updated pipeline reference integrates:

- mentions
- entity resolution
- extra steps and custom pipelines
- standardized feed pipelines
- refresh-driven re-execution
- safe post-processing hooks

Every pipeline now:

- extracts & resolves mentions
- aligns with registries
- contributes to the knowledge graph
- accepts extra steps without core modification

This document replaces the previous pipelines reference entirely.
