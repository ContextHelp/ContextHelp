import type { EntitySummary, Job, KnowledgeObject, Profile } from '../api/types';
import type { Stance } from '../ui/stance';

/**
 * What the data layer reads, as a port. The worker's knowledge service
 * (typed RPC) implements it in the extension; tests pass a fake. Pages never
 * call HTTP or RPC for knowledge themselves: they use the hooks over this.
 */
export interface KnowledgeSource {
  search(q: string, params: SearchParams): Promise<SearchPage>;
  objects: { get(id: string): Promise<KnowledgeObject> };
  entities: {
    get(slug: string): Promise<EntitySummary>;
    backlinks(slug: string): Promise<KnowledgeObject[]>;
  };
  jobs: { list(params: { cursor?: string }): Promise<JobsPage> };
  profiles(): Promise<Profile[]>;
  captures: { list(): Promise<CaptureSummary[]> };
  session: {
    get(): Promise<Session>;
    setActiveProfile(slug: string | null): Promise<void>;
  };
  /**
   * Changes made elsewhere (another extension page, the worker): session
   * switched, captures moved state. Optional; without it only the event
   * feed and this page's own writes refresh data.
   */
  subscribe?(listener: (change: SourceChange) => void): () => void;
}

export interface SearchParams {
  /** Active profile (a lens; part of every cache key). */
  profile: string | null;
  facets?: Record<string, string[]>;
  cursor?: string;
  limit: number;
  sort?: string;
}

export interface SearchPage {
  items: KnowledgeObject[];
  total?: number;
  /** Next page; absent on the last one. */
  cursor?: string;
}

export interface JobsPage {
  items: Job[];
  cursor?: string;
}

export interface Session {
  activeProfile: string | null;
}

/** A capture as lists show it; the captures model owns the full record. */
export interface CaptureSummary {
  id: string;
  kind: 'page' | 'selection' | 'element' | 'item' | 'note';
  url: string;
  title: string;
  profile: string;
  state: 'pending' | 'queued' | 'sent' | 'done' | 'failed' | 'rejected' | 'unauthorized';
  stance?: Stance;
  note?: string;
  objectId?: string;
  createdAt: string;
  updatedAt: string;
}

export type SourceChange = { kind: 'session' } | { kind: 'captures' } | { kind: 'jobs' };

/**
 * A source method whose server side is not built yet. Matched by name, not
 * class: it may cross the RPC boundary as plain data.
 */
export class NotSupported extends Error {
  override readonly name = 'NotSupported';
  constructor(feature: string) {
    super(`${feature} is not supported by this server`);
  }
}

export function isNotSupported(e: unknown): boolean {
  return typeof e === 'object' && e !== null && (e as { name?: unknown }).name === 'NotSupported';
}
