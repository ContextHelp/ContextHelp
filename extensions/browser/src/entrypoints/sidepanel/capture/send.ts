import type { SuggestionFeedback } from '../../../api/types';
import type { CaptureKind, Stance } from '../../../models/captures';
import { parseHint } from '../../../hint';
import type { CaptureService, ExtractKind } from '../../../services/contracts';
import type { InboxService } from '../../../services/inbox';

/** What the form holds when the user submits. */
export interface Draft {
  kind: CaptureKind;
  /** The tab the form shows; the worker reads its URL from the browser. */
  tabId?: number;
  /** The Note tab's text (inbox content). */
  text: string;
  hint: string;
  note: string;
  stance: Stance | null;
  /** Decisions on suggested chips; clips only (the inbox takes none). */
  feedback?: SuggestionFeedback[];
  /** "Add to it": the object a clip becomes part of; never on a note. */
  attachTo?: string;
  /** Element only: the picked element, read again by the worker on send. */
  selector?: string;
}

export interface Senders {
  capture: Pick<CaptureService, 'request' | 'submit' | 'list'>;
  inbox: InboxService;
}

/** The submit had nothing to act on: no tab, or no text for a note. */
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
 * One user action, sent: a note goes to the inbox service with the tab it
 * shows as its source; an element is the one picked in the form; a clip is staged
 * for the tab (`request`) and that one capture submitted at once (the
 * form's submit is "Capture 1"). A re-clip of the same content within a
 * minute answers the earlier capture: already submitted, it counts as
 * sent; refused before it had content, its reason is thrown. The worker's
 * refusals (CaptureRefused, CaptureOff, LimitReached) pass through.
 */
export async function send(d: Draft, s: Senders): Promise<void> {
  if (d.kind === 'note') {
    const content = d.text.trim();
    if (!content) throw new NothingToSend('nothing to send');
    if (d.tabId === undefined) throw new NothingToSend('no tab');
    await s.inbox.send({ tabId: d.tabId, content, ...metaOf(d) });
    return;
  }
  if (d.tabId === undefined) throw new NothingToSend('no tab');
  const feedback = d.feedback?.length ? { suggestionsFeedback: d.feedback } : {};
  const attach = d.attachTo ? { attachTo: d.attachTo } : {};
  const { captureId } = await s.capture.request({
    kind: d.kind as ExtractKind,
    tabId: d.tabId,
    meta: { ...metaOf(d), ...feedback, ...attach },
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
