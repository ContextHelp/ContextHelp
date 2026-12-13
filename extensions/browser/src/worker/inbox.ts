import type { CaptureJobs } from '../jobs/registry';
import { originOf, type CaptureStore } from '../models/captures';
import { checkDomain } from '../models/outbound';
import { LimitReached } from '../services/contracts';
import type { InboxNote, InboxService } from '../services/inbox';
import { capturableUrl, checkedMentions, checkedStance, type CaptureSettings, type TabFacts } from './capture';

export interface InboxWorkerDeps {
  captures: CaptureStore;
  jobs: Pick<CaptureJobs, 'submit'>;
  /** The focused window's active tab, as the browser reports it; undefined when there is none. */
  activeTab: () => Promise<TabFacts | undefined>;
  settings: () => Promise<CaptureSettings>;
}

/**
 * Note to inbox, served by the worker to extension pages. The source is the
 * active tab's URL, read from the browser here, never from the caller; the
 * tab is refused as a capture refuses it (incognito, the configured server,
 * not http(s)), then by the domain lists. The note is stored as a `note`
 * capture bound to the configured server and submitted at once: the daily
 * limit is counted before any server call (refused whole, the note dropped,
 * nothing sent), and the submit job redacts and posts it with the token,
 * in the worker, with an idempotency key kept across retries.
 */
export class InboxWorker implements InboxService {
  constructor(private readonly deps: InboxWorkerDeps) {}

  async send(input: InboxNote): Promise<{ captureId: string }> {
    const { captures, jobs, activeTab } = this.deps;
    const content = input.content.trim();
    if (!content) throw new Error('inbox: empty note');
    const s = await this.deps.settings();
    const serverOrigin = originOf(s.serverUrl);
    const mentions = checkedMentions(input);
    const stance = checkedStance(input);
    const profile = (input.profile ?? s.defaultProfile).trim();
    const note = input.note?.trim() ?? '';

    const url = capturableUrl((await activeTab()) ?? { incognito: false }, serverOrigin);
    checkDomain(url, s.rules);

    const staged = await captures.stage(
      {
        kind: 'note',
        url,
        title: '',
        sourceKey: '',
        fingerprint: '',
        hints: [...(input.hints ?? [])],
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
