import type { SuggestResponse } from '../api/types';
import type { Embedding } from '../assist/suggest';

const KINDS: ReadonlySet<unknown> = new Set<Embedding>(['none', 'local', 'hosted']);

/**
 * The embedder each server would use on draft content, per server origin
 * (ADR-092 rule 18). One instance serves the worker: every suggest answer
 * (`GET ?q` and `POST`) sets it, naming the server's embedder whether or
 * not that request embedded anything. In memory, forgotten when the worker
 * stops. A value that is not a known kind is ignored, so the server is
 * taken as possibly hosted.
 */
export class EmbeddingKinds {
  private readonly kinds = new Map<string, Embedding>();

  get(origin: string): Embedding | undefined {
    return this.kinds.get(origin);
  }

  note(origin: string, kind: unknown): void {
    if (KINDS.has(kind)) this.kinds.set(origin, kind as Embedding);
  }

  /** A suggest answer from `origin`, `GET ?q` or `POST`: its `embedding` replaces what was known. */
  fromSuggest(origin: string, answer: Pick<SuggestResponse, 'embedding'>): void {
    this.note(origin, answer.embedding);
  }
}
