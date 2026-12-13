/** Wire types for the ctxt REST API (docs/api/api-rest.md). */

/** Fields every browser capture body shares. */
export interface CaptureBase {
  url: string;
  title: string;
  pipeline?: string;
  auth_state?: string;
  hints?: string[];
  note?: string;
  profile?: string;
  source_key?: string;
  idempotency_key?: string;
}

/** POST /api/v1/capture/page */
export type CapturePageRequest = CaptureBase & { content: string };

/** POST /api/v1/capture/selection */
export type CaptureSelectionRequest = CaptureBase & { selection: string };

/** POST /api/v1/capture/element */
export type CaptureElementRequest = CaptureBase & { selector: string; content: string };

/** 202 answer to a capture or analyze submission. */
export interface CaptureResponse {
  job_id: string;
}

/** POST /api/v1/inbox; answered 201 with the stored KnowledgeObject. */
export interface InboxRequest {
  content: string;
  type?: string;
  source?: string;
  inbox_note?: string;
  hints?: string[];
  mentions?: string[];
  profile?: string;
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

/** GET /api/v1/jobs/{id} (subset). */
export interface Job {
  id: string;
  status: JobStatus;
  pipeline: string;
  source: string;
  /** Empty unless the job failed. */
  error?: string;
  type?: string;
  /** Object the job produced, once completed. */
  result_id?: string;
  created_at?: string;
  updated_at?: string;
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

/** A knowledge object (subset). The server omits empty fields. */
export interface KnowledgeObject {
  id: string;
  type: string;
  subtype?: string;
  source?: string;
  tags?: Tag[];
  summaries?: string[];
  status?: string;
  /** Owning profile; absent = global. */
  profile_id?: string;
  /** Entity URIs, e.g. `ctxt://entity/...`. */
  mentions?: string[];
  graph?: ObjectGraph;
  created_at?: string;
  updated_at?: string;
}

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

/** GET /api/v1/profiles row. */
export interface Profile {
  slug: string;
  description: string;
  tags: string[];
  default: boolean;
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

export interface TagSummary {
  label: string;
  count?: number;
}
