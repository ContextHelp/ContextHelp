import { useEffect, useMemo, useRef, useState } from 'react';
import { usePersisted } from '@exo/adapter-react/storage';
import { describeError } from '../../api/errors';
import { buildAnalyzeRequest } from '../../capture';
import { activePage, type Page } from '../../page';
import { apiService } from '../../services/api';
import { BUILD, defaultProfile, serverUrl } from '../../settings';
import { HintField } from './HintField';

declare const chrome: { runtime: { openOptionsPage(): Promise<void> } };

type Status =
  | { kind: 'idle' }
  | { kind: 'sending' }
  | { kind: 'done'; jobId: string }
  | { kind: 'error'; message: string };

/** A fresh object over the worker's api service proxy. */
function wrap(api: ReturnType<typeof apiService.get>) {
  return {
    analyze: (req: Parameters<typeof api.analyze>[0]) => api.analyze(req),
    entities: (q: string, limit: number) => api.entities(q, limit),
    tags: (prefix: string, limit: number) => api.tags(prefix, limit),
    isOwner: () => api.isOwner(),
  };
}

/** The note hint for the owner's credential: no one else reads the note. */
const OWNER_NOTE_HINT = 'notes are private to you';
/**
 * The note hint for any other credential, and while the caller is unknown:
 * true for every caller, since the owner reads notes a restricted principal
 * writes, the people the owner shares with do not, and the writer does not get
 * the note back.
 */
const RESTRICTED_NOTE_HINT =
  "the server owner can read your notes; people they share with cannot. you won't see it again";

export function App() {
  const [url] = usePersisted(serverUrl);
  const [profile] = usePersisted(defaultProfile);
  const [page, setPage] = useState<Page | null>(null);
  const [hint, setHint] = useState('');
  const [submitted, setSubmitted] = useState(false);
  const [note, setNote] = useState('');
  const [status, setStatus] = useState<Status>({ kind: 'idle' });
  // One key per form session: a retry after a lost response is idempotent.
  const key = useRef(crypto.randomUUID());

  useEffect(() => {
    void activePage().then(setPage);
  }, []);

  // Server calls run in the worker, which holds the token. A new object
  // per saved server URL resets the suggestion cache when it changes.
  const client = useMemo(() => (url === undefined ? null : wrap(apiService.get())), [url]);

  // Unknown until the worker answers; a failure leaves it false.
  const [owner, setOwner] = useState(false);
  useEffect(() => {
    setOwner(false);
    if (!client) return;
    let live = true;
    client.isOwner().then(
      (yes) => live && setOwner(yes),
      () => undefined,
    );
    return () => {
      live = false;
    };
  }, [client]);

  const canSend = !!client && !!page?.captureUrl && status.kind !== 'sending';

  async function submit() {
    if (!client || !page?.captureUrl) return;
    setSubmitted(true);
    setStatus({ kind: 'sending' });
    try {
      const res = await client.analyze(
        buildAnalyzeRequest(
          { captureUrl: page.captureUrl, title: page.title, hint, note, profile: profile ?? '' },
          key.current,
        ),
      );
      setStatus({ kind: 'done', jobId: res.job_id });
    } catch (e) {
      setStatus({ kind: 'error', message: describeError(e) });
    }
  }

  if (status.kind === 'done') {
    return (
      <main>
        <h1>Captured</h1>
        <p role="status">
          Queued as job <code>{status.jobId}</code>.
        </p>
        <button onClick={() => window.close()}>Close</button>
      </main>
    );
  }

  return (
    <main>
      <h1>
        ctxt{BUILD.badge && <span className="badge"> {BUILD.badge}</span>}
      </h1>
      {page === null ? (
        <p>Reading the current tab…</p>
      ) : (
        <section aria-label="Current page">
          <p className="title">{page.title || '(untitled)'}</p>
          <p className="url">{page.url || '(no URL)'}</p>
          {!page.captureUrl && (
            <p role="alert">Only http and https pages can be captured.</p>
          )}
        </section>
      )}

      <form
        onSubmit={(e) => {
          e.preventDefault();
          void submit();
        }}
      >
        <HintField
          value={hint}
          onChange={(v) => {
            setHint(v);
            setSubmitted(false);
          }}
          client={client}
          forceValidate={submitted}
        />
        <div className="field">
          <label htmlFor="note">Note (optional)</label>
          <textarea
            id="note"
            rows={2}
            value={note}
            aria-describedby="note-hint"
            onChange={(e) => setNote(e.target.value)}
          />
          <small id="note-hint">{owner ? OWNER_NOTE_HINT : RESTRICTED_NOTE_HINT}</small>
        </div>
        <button type="submit" disabled={!canSend}>
          {status.kind === 'sending' ? 'Capturing…' : 'Capture page'}
        </button>
      </form>

      {status.kind === 'error' && <p role="alert">{status.message}</p>}
      <p>
        <a
          href="#"
          onClick={(e) => {
            e.preventDefault();
            void chrome.runtime.openOptionsPage();
          }}
        >
          Options
        </a>
      </p>
    </main>
  );
}
