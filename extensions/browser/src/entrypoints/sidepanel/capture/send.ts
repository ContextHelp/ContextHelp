import type { SuggestionFeedback } from '../../../api/types';
import type { Stance } from '../../../models/captures';
import { parseHint } from '../../../hint';
import type { CaptureService, ExtractKind } from '../../../services/contracts';

/** What the form holds when the user submits. */
export interface Draft {
  kind: ExtractKind;
  /** The tab the form shows; the worker reads its URL from the browser. */
  tabId?: number;
  hint: string;
  note: string;
  stance: Stance | null;
  /** Decisions on suggested chips. */
  feedback?: SuggestionFeedback[];
  /** Element only: the picked elements, in order, read again by the worker on send. */
  selectors?: string[];
}

export interface Senders {
  capture: Pick<CaptureService, 'request' | 'submit' | 'list'>;
}

/** The submit had nothing to act on: no tab. */
export class NothingToSend extends Error {
  override readonly name = 'NothingToSend';
}

/** A capture refused before it had content; `message` is its fixed reason. */
export class Refused extends Error {
  override readonly name = 'Refused';
}

/**
 * The request fields every kind shares; empty ones are left out. No
 * profile: the worker stamps it.
 */
function metaOf(d: Draft) {
  const { hints, mentions } = parseHint(d.hint);
  const note = d.note.trim();
  return {
    ...(hints.length ? { hints } : {}),
    ...(mentions.length ? { mentions } : {}),
    ...(note ? { note } : {}),
    ...(d.stance ? { stance: d.stance } : {}),
  };
}

/**
 * One user action, sent: elements are those staged in the form, one
 * capture; a capture is staged for the tab (`request`) and that one
 * capture submitted at once. A repeat of the same content within a minute
 * answers the earlier capture: already submitted, it counts as sent;
 * refused before it had content, its reason is thrown. The worker's
 * refusals (CaptureRefused, CaptureOff, LimitReached) pass through.
 */
export async function send(d: Draft, s: Senders): Promise<void> {
  if (d.tabId === undefined) throw new NothingToSend('no tab');
  if (d.kind === 'element' && !d.selectors?.length) throw new NothingToSend('no element');
  const feedback = d.feedback?.length ? { suggestionsFeedback: d.feedback } : {};
  const { captureId } = await s.capture.request({
    kind: d.kind,
    tabId: d.tabId,
    meta: { ...metaOf(d), ...feedback },
    ...(d.kind === 'element' ? { selectors: [...(d.selectors ?? [])] } : {}),
  });
  try {
    await s.capture.submit([captureId]);
  } catch (e) {
    if ((e as { name?: unknown } | null)?.name !== 'InvalidTransition') throw e;
    const earlier = (await s.capture.list()).find((c) => c.id === captureId);
    if (earlier?.state === 'rejected' && earlier.error) throw new Refused(earlier.error);
    if (!earlier || !['queued', 'sent', 'done'].includes(earlier.state)) throw e;
  }
}
