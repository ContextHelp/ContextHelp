import type { AnalyzeRequest } from './api/types';
import { parseHint } from './hint';

export interface CaptureInput {
  captureUrl: string;
  title: string;
  hint: string;
  note: string;
  profile: string;
}

/**
 * Build the analyze body; empty optional fields are omitted.
 * No suggestions_feedback from any build: its consent (Firefox technicalAndInteraction) is unreadable until Exo exposes a grant check.
 */
export function buildAnalyzeRequest(i: CaptureInput, key: string): AnalyzeRequest {
  const { hints, mentions } = parseHint(i.hint);
  const note = i.note.trim();
  const profile = i.profile.trim();
  return {
    content: i.captureUrl,
    type: 'url',
    source: 'browser-extension',
    ...(i.title ? { source_title: i.title } : {}),
    ...(hints.length ? { hints } : {}),
    ...(mentions.length ? { mentions } : {}),
    ...(profile ? { profile } : {}),
    ...(note ? { note } : {}),
    idempotency_key: key,
  };
}
