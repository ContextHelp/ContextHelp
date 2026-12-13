import type { KnowledgeObject } from '../api/types';
import type { ObjectSummary } from '../ui/composites/types';

/**
 * Row view of a knowledge object. The server has no title field: the first
 * summary line stands in, then the source, then the id.
 */
export function toObjectSummary(o: KnowledgeObject, reason?: string): ObjectSummary {
  const summary = o.summaries?.find((s) => s.trim())?.trim().split('\n')[0];
  return {
    id: o.id,
    title: summary || o.source || o.id,
    type: o.subtype || o.type,
    date: o.updated_at || o.created_at,
    source: o.source,
    tags: o.tags?.map((t) => t.label),
    reason,
  };
}
