import { useEffect, useMemo, useState, type FormEvent } from 'react';
import { usePersisted } from '@exo/adapter-react/storage';
import { useGranted } from '@exo/adapter-react/permissions';
import { permissions } from '@exo/permissions';
import { serverPattern } from '../../origin';
import { apiToken, defaultProfile, serverUrl } from '../../settings';

/** Whether the browser currently lets the extension reach the server origin. */
function AccessState({ pattern }: { pattern: string }) {
  const handle = useMemo(() => permissions.host(pattern), [pattern]);
  const granted = useGranted(handle);
  return <>{granted ? 'Access to this server is allowed.' : 'Access is requested when you save.'}</>;
}

export function Options() {
  const [savedUrl, setSavedUrl] = usePersisted(serverUrl);
  const [savedToken, setSavedToken] = usePersisted(apiToken);
  const [savedProfile, setSavedProfile] = usePersisted(defaultProfile);

  const [url, setUrl] = useState('');
  const [token, setToken] = useState('');
  const [profile, setProfile] = useState('');
  const [message, setMessage] = useState('');
  const hydrated = savedUrl !== undefined && savedToken !== undefined && savedProfile !== undefined;

  useEffect(() => {
    if (!hydrated) return;
    setUrl(savedUrl);
    setToken(savedToken);
    setProfile(savedProfile);
    // Seed the form once, when storage has hydrated.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [hydrated]);

  const pattern = useMemo(() => serverPattern(url), [url]);

  if (!hydrated) return null;

  async function save(e: FormEvent) {
    e.preventDefault();
    if (!pattern) {
      setMessage('Enter a valid http or https server URL.');
      return;
    }
    // Request first, directly in the click handler: an earlier await can
    // lose the user gesture the browser requires.
    const allowed = await permissions.host(pattern).ensure({ reason: 'Send captures to your ctxt server' });
    await setSavedUrl(url.trim());
    await setSavedToken(token);
    await setSavedProfile(profile.trim());
    setMessage(
      allowed
        ? 'Saved.'
        : 'Saved, but access to the server was not granted. Captures will fail until you allow it.',
    );
  }

  return (
    <main className="wide">
      <h1>ctxt options</h1>
      <form onSubmit={(e) => void save(e)}>
        <div className="field">
          <label htmlFor="serverUrl">Server URL</label>
          <input id="serverUrl" type="url" required value={url} onChange={(e) => setUrl(e.target.value)} />
          <small>
            {pattern === null ? 'Not a valid http(s) URL.' : <AccessState pattern={pattern} />}
          </small>
        </div>
        <div className="field">
          <label htmlFor="apiToken">API token</label>
          <input
            id="apiToken"
            type="password"
            autoComplete="off"
            value={token}
            onChange={(e) => setToken(e.target.value)}
          />
          <small>Stored unencrypted in this browser profile.</small>
        </div>
        <div className="field">
          <label htmlFor="defaultProfile">Default profile (optional)</label>
          <input id="defaultProfile" value={profile} onChange={(e) => setProfile(e.target.value)} />
        </div>
        <button type="submit">Save</button>
      </form>
      {message && <p role="status">{message}</p>}
    </main>
  );
}
