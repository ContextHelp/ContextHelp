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
  /** Element only: the picked element, read again by the worker on send. */
  selector?: string;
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
 * One user action, sent: an element is the one picked in the form; a
 * capture is staged for the tab (`request`) and that one capture
 * submitted at once. A repeat of the same content within a minute answers
 * the earlier capture: already submitted, it counts as sent; refused
 * before it had content, its reason is thrown. The worker's refusals
 * (CaptureRefused, CaptureOff, LimitReached) pass through.
 */
export async function send(d: Draft, s: Senders): Promise<void> {
  if (d.tabId === undefined) throw new NothingToSend('no tab');
  const feedback = d.feedback?.length ? { suggestionsFeedback: d.feedback } : {};
  const { captureId } = await s.capture.request({
    kind: d.kind,
    tabId: d.tabId,
    meta: { ...metaOf(d), ...feedback },
    ...(d.kind === 'element' && d.selector !== undefined ? { selector: d.selector } : {}),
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
