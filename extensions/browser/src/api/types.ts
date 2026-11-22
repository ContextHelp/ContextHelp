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

export interface AnalyzeResponse {
  job_id: string;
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

export type ApiErrorKind =
  | 'unauthorized'
  | 'bad-request'
  | 'not-found'
  | 'server'
  | 'network';

export class ApiError extends Error {
  constructor(
    readonly kind: ApiErrorKind,
    message: string,
    readonly status?: number,
  ) {
    super(message);
    this.name = 'ApiError';
  }
}
