import { useEffect, useMemo, useRef, useState } from 'react';
import { usePersisted } from '@exo/adapter-react/storage';
import { createClient, describeError } from '../../api/client';
import { buildAnalyzeRequest } from '../../capture';
import { parseHint } from '../../hint';
import { activePage, type Page } from '../../page';
import { effectiveServer } from '../../env/definitions';
import { apiToken, BUILD, defaultProfile, serverUrl } from '../../settings';
import { HintField } from './HintField';

declare const chrome: { runtime: { openOptionsPage(): Promise<void> } };

type Status =
  | { kind: 'idle' }
  | { kind: 'sending' }
  | { kind: 'done'; jobId: string }
  | { kind: 'error'; message: string };

export function App() {
  const [url] = usePersisted(serverUrl);
  const [token] = usePersisted(apiToken);
  const [profile] = usePersisted(defaultProfile);
  const [page, setPage] = useState<Page | null>(null);
  const [hint, setHint] = useState('');
  const [note, setNote] = useState('');
  const [status, setStatus] = useState<Status>({ kind: 'idle' });
  // One key per popup session: a retry after a lost response is idempotent.
  const key = useRef(crypto.randomUUID());

  useEffect(() => {
    void activePage().then(setPage);
  }, []);

  const client = useMemo(
    () =>
      url === undefined
        ? null
        : createClient({ serverUrl: effectiveServer(url, BUILD), apiToken: token || undefined }),
    [url, token],
  );
  const parsed = useMemo(() => parseHint(hint), [hint]);

  const canSend = !!client && !!page?.captureUrl && status.kind !== 'sending';

  async function submit() {
    if (!client || !page?.captureUrl) return;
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
        <HintField value={hint} onChange={setHint} client={client} />
        {parsed.invalid.length > 0 && (
          <p className="warn">
            Not a valid mention (sent as a plain hint): {parsed.invalid.join(', ')}. Prefix with <code>\</code> to send a literal @.
          </p>
        )}
        <div className="field">
          <label htmlFor="note">Note (optional)</label>
          <textarea id="note" rows={2} value={note} onChange={(e) => setNote(e.target.value)} />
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
