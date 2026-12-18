/** Wire types for the ctxt REST API (docs/api/api-rest.md). */
import type { Stance } from '../models/captures';

/**
 * Expiry and encryption a capture or inbox body may ask for; the server
 * persists them on the resulting object.
 */
export interface Retention {
  /** RFC 3339 timestamp. */
  expires_at?: string;
  /** What to expire at expires_at, in plain words; absent = everything. */
  expiry_scope?: string;
  encrypt?: boolean;
  /** What to encrypt, in plain words; absent = the whole content. */
  encrypt_scope?: string;
}

/** Fields every browser capture body shares (handlers_capture.go). */
export interface CaptureBase extends Retention {
  url: string;
  title: string;
  pipeline?: string;
  auth_state?: string;
  hints?: string[];
  /** `@ns.name` entity mentions; resolved as the inbox resolves them. */
  mentions?: string[];
  note?: string;
  stance?: Stance;
  profile?: string;
  source_key?: string;
  /** Replays carrying the same key resolve to the first job. */
  idempotency_key?: string;
  /** Object the capture becomes part of, instead of the page object. */
  attach_to?: string;
  /** Accept/dismiss decisions on suggested tags and mentions; owner only. */
  suggestions_feedback?: SuggestionFeedback[];
  /** The page visit a "Capture N" batch came from; shared by the batch. */
  sitting_id?: string;
}

/** One accept/dismiss decision on a suggestion: a tag label or an `@ns.name` mention. */
export interface SuggestionFeedback {
  value: string;
  kind: 'tag' | 'mention';
  accepted: boolean;
}

/** POST /api/v1/capture/page */
export type CapturePageRequest = CaptureBase & { content: string };

/**
 * POST /api/v1/capture/preview: a dry run of a server-fetched
 * capture. The URL and an optional pipeline only; the server refuses any
 * other field, so no page content can ride along.
 */
export interface CapturePreviewRequest {
  url: string;
  pipeline?: string;
}

/** What a server-fetched capture would fetch and keep (internal/service CaptureFetched). */
export interface CaptureFetched {
  source: string;
  title?: string;
  type?: string;
  subtype?: string;
  content_type?: string;
  steps: string[];
  metadata?: Record<string, unknown>;
}

/** The dry run's answer: no object, no job. */
export interface CapturePreviewResponse {
  pipeline: string;
  /** The step that fetches the source, e.g. github_repo_fetcher. */
  strategy: string;
  fetched: CaptureFetched;
  word_estimate: number;
}

/** A selection's text-quote anchor (internal/storage QuoteAnchor). */
export interface QuoteAnchorBody {
  exact: string;
  prefix: string;
  suffix: string;
}

/** One change of an object's stance, oldest first in `stance_history`. */
export interface StanceChange {
  previous: Stance | null;
  next: Stance | null;
  changed_at: string;
  principal?: string;
}

/**
 * A highlight capture of a page, as GET /api/v1/captures answers it. The
 * owner's rows carry `note`, `stance` and `stance_history`; a viewer's
 * carry none of the three keys.
 */
export interface PageCaptureRow {
  object_id: string;
  anchor: QuoteAnchorBody;
  created_at: string;
  note?: string;
  stance?: Stance | null;
  stance_history?: StanceChange[];
}

/**
 * GET /api/v1/captures: a page of at most 500 rows, oldest first;
 * `next_cursor` is an opaque string while more follow, null on the last
 * page (sent back as `cursor` it fetches the next page), as on
 * GET /api/v1/lists/{id}/items.
 */
export interface PageCapturesResponse {
  data: PageCaptureRow[];
  total: number;
  next_cursor: string | null;
}

/** POST /api/v1/capture/selection */
export type CaptureSelectionRequest = CaptureBase & { selection: string; anchor?: QuoteAnchorBody };

/** One element of an element capture: its CSS selector, its text, optionally the nearest heading. */
export interface CaptureElementBody {
  selector: string;
  content: string;
  heading?: string;
}

/** POST /api/v1/capture/element: one or more elements, in order; the server refuses any other key. */
export type CaptureElementRequest = CaptureBase & { elements: CaptureElementBody[] };

/** The list an item was taken from (`POST /capture/item`). */
export interface ItemListBody {
  url: string;
  query?: string;
  pages?: string[];
}

/**
 * POST /api/v1/capture/item: one item of a list or grid. No `url`, `title`,
 * `source_key` or `attach_to`: the item is keyed on `source` and linked
 * into its list.
 */
export interface CaptureItemRequest extends Retention {
  content: string;
  source?: string;
  fields?: Partial<Record<'title' | 'link' | 'authors' | 'date' | 'summary', string>>;
  list: ItemListBody;
  pipeline?: string;
  auth_state?: string;
  hints?: string[];
  mentions?: string[];
  note?: string;
  stance?: Stance;
  profile?: string;
  idempotency_key?: string;
  suggestions_feedback?: SuggestionFeedback[];
  sitting_id?: string;
}

/** 202 (`job_id`, a new item) or 200 (`object_id`, an item already stored) to `POST /capture/item`. */
export interface CaptureItemResponse {
  job_id?: string;
  object_id?: string;
  list_id?: string;
}

/** 202 answer to a capture or analyze submission. */
export interface CaptureResponse {
  job_id: string;
}

/** POST /api/v1/inbox; answered 201 with the stored KnowledgeObject. */
export interface InboxRequest extends Retention {
  content: string;
  type?: string;
  source?: string;
  inbox_note?: string;
  hints?: string[];
  mentions?: string[];
  profile?: string;
  stance?: Stance;
  /** Replays carrying the same key resolve to the first stored object (per principal). */
  idempotency_key?: string;
}

/** POST /api/v1/analyze */
export interface AnalyzeRequest {
  content: string;
  type: 'url';
  source: string;
  source_title?: string;
  hints?: string[];
  mentions?: string[];
  profile?: string;
  note?: string;
  idempotency_key: string;
}

export type AnalyzeResponse = CaptureResponse;

export type JobStatus = 'pending' | 'running' | 'completed' | 'failed' | 'cancelled';

/** GET /api/v1/jobs/{id} (storage.Job, subset). */
export interface Job {
  id: string;
  type: string;
  status: JobStatus;
  pipeline: string;
  source: string;
  /** Object the job produced; empty until completed. */
  result_id: string;
  /** Empty unless the job failed. */
  error: string;
  retry_count: number;
  max_retries: number;
  created_at: string;
  updated_at: string;
  started_at?: string;
  completed_at?: string;
}

/** GET /api/v1/capture/recent */
export interface RecentCapturesResponse {
  items: Job[];
  total: number;
}

export interface Tag {
  label: string;
  weight?: number;
  source?: string;
}

export interface GraphNode {
  id: string;
  node_type: string;
  label?: string;
  content?: string;
  order: number;
  metadata?: Record<string, unknown>;
}

export interface GraphEdge {
  id: string;
  from_id: string;
  to_id: string;
  edge_type: string;
  weight?: number;
  metadata?: Record<string, unknown>;
}

export interface ObjectGraph {
  nodes?: GraphNode[];
  edges?: GraphEdge[];
}

/** A knowledge object (storage.KnowledgeObject, subset). The server omits empty fields. */
export interface KnowledgeObject {
  id: string;
  type: string;
  subtype?: string;
  source?: string;
  source_key?: string;
  pipeline?: string;
  inbox_note?: string;
  tags?: Tag[];
  summaries?: string[];
  status?: string;
  /** Owning profile; absent = global. */
  profile_id?: string;
  /** Entity URIs, e.g. `ctxt://entity/...`. */
  mentions?: string[];
  graph?: ObjectGraph;
  /** Write count; send it back as `ifMatch` for a conditional patch. */
  version?: ObjectVersion;
  created_at: string;
  updated_at: string;
}

/**
 * An object's version: 1 when created, one more on every write. The server
 * sends it as a JSON number on every object read (and as the ETag) and takes
 * it back as If-Match on PATCH /api/v1/objects/{id}.
 */
export type ObjectVersion = number;

/** GET /api/v1/search */
export interface SearchResponse {
  data: KnowledgeObject[];
  total: number;
}

export interface SearchOptions {
  limit?: number;
  offset?: number;
  /** Focus profile: a lens, never narrows results. */
  profile?: string;
}

/** GET /api/v1/whoami (subset): the caller the token resolves to. */
export interface Whoami {
  principal: string;
  roles: string[];
  scopes: string[];
  via: string;
  /** Set for a principal other than the owner that a share applies to. */
  shared?: { owner: string; policies: string[] };
}

/** The principal id of the server owner: the one caller every read is unrestricted for. */
export const OWNER_PRINCIPAL = 'owner';

/** GET /api/v1/profiles row. */
export interface Profile {
  slug: string;
  description: string;
  tags: string[];
  default: boolean;
}

/** A pipeline as the picker shows it (GET /pipelines, which also sends steps and more). */
export interface PipelineSummary {
  name: string;
  description: string;
}

export type HealthStatus = 'healthy' | 'degraded' | 'failed' | 'upgrading';

/** GET /healthz (subset; a redacted instance may send only `health`). */
export interface Health {
  health: HealthStatus;
  version?: string;
  uptime_seconds?: number;
}

export interface EntitySummary {
  slug: string;
  title?: string;
  namespace?: string;
}

/** GET /api/v1/entities/{slug}/stance: the owner's objects mentioning the entity, by stance. */
export interface EntityStanceSpread {
  total: number;
  by_stance: Record<Stance | 'none', number>;
}

export interface TagSummary {
  label: string;
  count?: number;
}

/** POST /api/v1/related: a draft's URL, mentions and, when allowed, title and content. */
export interface RelatedDraftRequest {
  url: string;
  title?: string;
  content?: string;
  mentions?: string[];
  profile?: string;
  limit?: number;
  /** The server runs no hosted embedder on this draft's text (similar leg skipped). */
  no_hosted_embedding?: boolean;
}

/** Which backend a draft would reach: suggest `model`, or the related/seen-before `embedding`. */
export type BackendKind = 'none' | 'local' | 'hosted';

/** POST /api/v1/suggest/{tags,mentions}; no `content` sent is match-only. */
export interface SuggestDraftRequest {
  content?: string;
  url?: string;
  title?: string;
  profile?: string;
  limit?: number;
  /** The server sends this draft to no hosted model; a local one is unaffected. */
  no_hosted_model?: boolean;
}

export interface RelatedDraftRow {
  object_id: string;
  title: string;
  type: string;
  created_at: string;
  reason: 'same_source' | 'shared_mention' | 'similar';
  /** The owner's own stance, null when none; absent on a restricted caller's rows. */
  stance?: Stance | null;
}

export interface RelatedDraftResponse {
  data: RelatedDraftRow[];
  seen_before: { object_id: string; captured_at: string; count: number } | null;
  embedding: BackendKind;
}

/** One suggestion: a tag label as stored, or `@ns.name`. */
export interface SuggestionRow {
  value: string;
  kind: 'tag' | 'mention';
  existing: boolean;
  score?: number;
  count?: number;
}

/** Answer of GET and POST /api/v1/suggest/{tags,mentions}. */
export interface SuggestResponse {
  data: SuggestionRow[];
  /** Unknown values (an older server) arrive as sent; readers check them. */
  model?: string;
  embedding?: string;
}
