import type { CaptureJobs } from '../jobs/registry';
import { originOf, type CaptureStore } from '../models/captures';
import { MAX_MARKDOWN_BYTES } from '../models/markdown';
import { CaptureRefused, checkDomain } from '../models/outbound';
import { LimitReached } from '../services/contracts';
import type { InboxNote, InboxService } from '../services/inbox';
import { capturableUrl, checkedMentions, checkedStance, stampedProfile, type CaptureSettings, type TabFacts, type TabInfo } from './capture';

export interface InboxWorkerDeps {
  captures: CaptureStore;
  jobs: Pick<CaptureJobs, 'submit'>;
  /** Reads a tab from the browser; rejects when the tab is gone. */
  tabInfo: TabInfo;
  settings: () => Promise<CaptureSettings>;
}

const utf8 = new TextEncoder();
const bytes = (s: string): number => utf8.encode(s).length;

/**
 * Typed text over the cap page markdown has (NFR-4) is refused: content,
 * note and the hints together are each held to it.
 */
function checkSize(content: string, note: string, hints: readonly string[]): void {
  const hintBytes = hints.reduce((n, h) => n + bytes(h), 0);
  if ([bytes(content), bytes(note), hintBytes].some((n) => n > MAX_MARKDOWN_BYTES)) throw new CaptureRefused('size');
}

/**
 * Note to inbox, served by the worker to extension pages. The source is the
 * URL of the tab the panel names (the one it shows), read from the browser
 * here, never from the caller; a tab already closed is refused, and the
 * tab is refused as a capture refuses it (incognito, the configured server,
 * not http(s)), then by the domain lists. Content, note and hints over the
 * payload cap are refused before the tab is read. The note is stored as a `note`
 * capture bound to the configured server and submitted at once: the daily
 * limit is counted before any server call (refused whole, the note dropped,
 * nothing sent), and the submit job redacts and posts it with the token,
 * in the worker, with an idempotency key kept across retries.
 */
export class InboxWorker implements InboxService {
  constructor(private readonly deps: InboxWorkerDeps) {}

  async send(input: InboxNote): Promise<{ captureId: string }> {
    const { captures, jobs, tabInfo } = this.deps;
    const content = input.content.trim();
    if (!content) throw new Error('inbox: empty note');
    const s = await this.deps.settings();
    const serverOrigin = originOf(s.serverUrl);
    const mentions = checkedMentions(input);
    const stance = checkedStance(input);
    // The worker's, never the caller's.
    const profile = stampedProfile(s);
    const note = input.note?.trim() ?? '';
    const hints = [...(input.hints ?? [])];
    checkSize(content, note, hints);

    let tab: TabFacts;
    try {
      tab = await tabInfo.get(input.tabId);
    } catch {
      throw new CaptureRefused('gone');
    }
    const url = capturableUrl(tab, serverOrigin);
    checkDomain(url, s.rules);

    const staged = await captures.stage(
      {
        kind: 'note',
        url,
        title: '',
        sourceKey: '',
        fingerprint: '',
        hints,
        mentions,
        ...(profile ? { profile } : {}),
        ...(note ? { note } : {}),
        ...stance,
        sittingId: '',
        serverOrigin,
      },
      content,
    );
    const r = await jobs.submit([staged.id]);
    if (!r.ok) {
      await captures.discard(staged.id);
      throw new LimitReached(r);
    }
    return { captureId: staged.id };
  }
}
