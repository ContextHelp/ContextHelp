/**
 * Every typed contract between the extension's contexts. The worker serves
 * the services; extension pages call them through `get()`. Content scripts
 * are answered over their own protocol (src/content/protocol.ts), which the
 * worker calls per tab.
 */
import { defineService } from '@exo/messaging';
import type { Capture } from '../models/captures';
import type { ExtractKind } from '../content/protocol';

export { apiService } from './api';
export { knowledgeService } from './knowledge';
export type { KnowledgeService } from './knowledge';
export { settingsService } from './settings';
export type { ContentProtocol, ExtractKind, ExtractResult } from '../content/protocol';

/** What a capture gesture carries besides the page itself. */
export interface CaptureMeta {
  profile?: string;
  hints?: string[];
  note?: string;
}

export interface CaptureRequest {
  kind: ExtractKind;
  tabId: number;
  meta: CaptureMeta;
}

/** Stages, retries and lists captures; the worker submits them. */
export interface CaptureService {
  request(input: CaptureRequest): Promise<{ captureId: string }>;
  retry(captureId: string): Promise<void>;
  list(): Promise<Capture[]>;
}

/** What the server knows about a page URL: `total` objects carry it as their source. */
export interface Lookup {
  url: string;
  total: number;
}

/** URL lookups, cached in the worker. */
export interface LookupService {
  /** Null when lookups are off or the URL may not be looked up. */
  forUrl(url: string): Promise<Lookup | null>;
  invalidate(url: string): Promise<void>;
}

export const captureService = defineService<CaptureService>('capture');
export const lookupService = defineService<LookupService>('lookup');

/**
 * A service method the extension does not do yet (distinct from
 * `NotSupported`, a feature the server lacks). Matched by name: it crosses
 * RPC as plain data.
 */
export class NotImplemented extends Error {
  override readonly name = 'NotImplemented';
  constructor(method: string) {
    super(`${method} is not implemented yet`);
  }
}

export function isNotImplemented(e: unknown): boolean {
  return typeof e === 'object' && e !== null && (e as { name?: unknown }).name === 'NotImplemented';
}
