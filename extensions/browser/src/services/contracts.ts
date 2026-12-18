/**
 * Every typed contract between the extension's contexts. The worker serves
 * the services; extension pages call them through `get()`. Content scripts
 * are answered over their own protocol (src/content/protocol.ts), which the
 * worker calls per tab.
 */
import { defineService } from '@exo/messaging';
import type { ServerCapture } from '../data/source';
import type { Capture, Stance } from '../models/captures';
import type { DailyLimitRefusal } from '../models/daily-limit';
import type { ExtractKind, SelectionPeek } from '../content/protocol';
import type { SuggestionFeedback } from '../api/types';

export { apiService } from './api';
export { inboxService } from './inbox';
export type { InboxNote, InboxService } from './inbox';
export { knowledgeService } from './knowledge';
export { navigateService } from './navigate';
export type { NavigateService, Opening, Target } from './navigate';
export type { KnowledgeService } from './knowledge';
export { settingsService } from './settings';
export { EVENT_STREAM_PORT, type EventKind, type RelayedEvent } from './events';
export type { ContentProtocol, ExtractKind, ExtractResult, SelectionPeek } from '../content/protocol';

/**
 * What a capture gesture carries besides the page itself. No profile: the
 * worker stamps it (the session pick on the saved server, else the options
 * default), never the caller.
 */
export interface CaptureMeta {
  hints?: string[];
  /** `@ns.name` entity mentions. */
  mentions?: string[];
  note?: string;
  /** Only when the user picked one (a default shows in the form, preselected); absent = none. */
  stance?: Stance;
  /** Accept/dismiss decisions on suggested tags and mentions, sent with the capture only. */
  suggestionsFeedback?: SuggestionFeedback[];
  /** Object id the capture becomes part of ("Add to it"); absent = a new capture. */
  attachTo?: string;
}

export interface CaptureRequest {
  kind: ExtractKind;
  tabId: number;
  meta: CaptureMeta;
  /**
   * Element only: the elements `pick` answered, in order, each read from
   * the tab's top frame instead of starting the picker, staged as one
   * capture. Absent: the picker starts.
   */
  selectors?: string[];
}

/**
 * The element the picker took (`pick`): what the side panel shows while it
 * is staged there. Nothing is stored or sent; a capture of it reads the
 * element again by `selector`.
 */
// Type alias: it crosses the message bus.
export type PickedElement = {
  selector: string;
  /** The tab's URL as the browser reports it. */
  url: string;
  title: string;
  /** The element's markdown, cut short for display. */
  preview: string;
  /** How the side panel names it: tag and first class, as `figure.chart`. Shown, never sent. */
  label: string;
  /**
   * The click landed on a staged element: its place in the `staged` list
   * the pick named, as the page resolves those selectors now. Absent: not
   * one of them.
   */
  stagedIndex?: number;
};

/**
 * Stages, submits, retries and lists captures; the worker sends them. Job
 * outcomes are the worker's own business (event stream, job poll): no
 * method here lets a page report one.
 */
export interface CaptureService {
  /**
   * Stage a capture of the tab: pending, nothing sent. A re-clip of the
   * same content within a minute answers the earlier capture's id.
   */
  request(input: CaptureRequest): Promise<{ captureId: string }>;
  /**
   * Start the element picker in the tab's top frame and answer the element
   * the user clicks; nothing is staged or sent. `staged` (the panel's list,
   * in order; at most 50, none repeated) is drawn numbered on the page with
   * the picker bar. The same refusals as `request` before the tab is
   * touched; access not held is `GrantDenied`, with no record kept. Esc,
   * Done and `stopPick` pass the picker's cancel through, as does a
   * `stopPick` for the tab while the pick is still on its way there; Clear
   * on the bar passes `PickerCleared`. A round left idle for
   * `PICK_IDLE_MS` ends as `PickerIdle`, still up on the page: the panel
   * asks again.
   */
  pick(tabId: number, staged?: string[]): Promise<PickedElement>;
  /** The panel's Done picking: ends the pick in progress in the tab, if any. */
  stopPick(tabId: number): Promise<void>;
  /**
   * What the tab has selected right now, for the Selection tab's preview:
   * its start and length; '' and 0 for nothing. Null when the tab may not
   * be captured, access is not held or the tab does not answer. Nothing is
   * staged, sent or asked for.
   */
  selection(tabId: number): Promise<SelectionPeek | null>;
  /**
   * "Capture N": count the pending captures against the daily limit and
   * send them. A batch that would pass the limit is refused whole with
   * `LimitReached`; the captures stay pending.
   */
  submit(captureIds: string[]): Promise<void>;
  /**
   * A failed or rejected capture, sent again with the same idempotency key.
   * One the server failed is counted against its daily limit (the server
   * re-runs it); refused with `LimitReached`, still failed.
   */
  retry(captureId: string): Promise<void>;
  /**
   * A held capture, sent to the server now configured with the same key
   * and counted against its daily limit; refused with `LimitReached`.
   */
  resend(captureId: string): Promise<void>;
  /** Drop a capture that is not in flight, and its body. */
  discard(captureId: string): Promise<void>;
  list(): Promise<Capture[]>;
  /**
   * The configured server's recent capture jobs. A sent capture whose job
   * the list shows finished is settled on the way.
   */
  recent(): Promise<ServerCapture[]>;
}

/** What the server knows about a page URL: `total` objects carry it as their source. */
export interface Lookup {
  url: string;
  total: number;
}

/**
 * Lookups on the configured server. off: not in effect (turned off, or a
 * server not on this computer). unchecked: on, the history probe not
 * answered yet. on: the server confirmed it records no search history for
 * lookups. history-recorded: it did not confirm, so lookups stay off for it.
 */
export type LookupStatus = 'off' | 'unchecked' | 'on' | 'history-recorded';

/** URL lookups, cached in the worker. */
export interface LookupService {
  /** Null when lookups are off or the URL may not be looked up. */
  forUrl(url: string): Promise<Lookup | null>;
  invalidate(url: string): Promise<void>;
  status(): Promise<LookupStatus>;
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

/**
 * A pick round the user left idle: it is still up on the page, and the
 * next `pick` takes its place. Answered before the caller's own call
 * would time out. Matched by name: it crosses RPC as plain data.
 */
export class PickerIdle extends Error {
  override readonly name = 'PickerIdle';
  constructor() {
    super('no element picked yet');
  }
}

/**
 * A batch refused whole by the daily capture limit (ADR-092 rule 27):
 * nothing was counted or sent. Matched by name: it crosses RPC as plain
 * data, and the message says what is left today.
 */
export class LimitReached extends Error {
  override readonly name = 'LimitReached';
  constructor(readonly refusal: DailyLimitRefusal) {
    super(
      `Daily capture limit reached for ${refusal.origin}: ${refusal.left} of ${refusal.limit} left today. Nothing was sent.`,
    );
  }
}

export function isLimitReached(e: unknown): boolean {
  return typeof e === 'object' && e !== null && (e as { name?: unknown }).name === 'LimitReached';
}
