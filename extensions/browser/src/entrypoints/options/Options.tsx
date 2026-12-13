import { useEffect, useMemo, useState, type FormEvent } from 'react';
import { serverPattern } from '../../origin';
import { AccessState, ensureAccess } from '../../access';
import { checkServerUrl } from '../../env/server-url';
import { settingsService } from '../../services/settings';
import { BUILD } from '../../settings';

// Settings go through the worker, which alone holds the API token: the page
// learns only whether one is saved, and sends a new one write-only.
export function Options() {
  const settings = useMemo(() => settingsService.get(), []);
  const [hydrated, setHydrated] = useState(false);
  const [hasToken, setHasToken] = useState(false);
  const [name, setName] = useState('');
  const [url, setUrl] = useState('');
  const [token, setToken] = useState('');
  const [profile, setProfile] = useState('');
  const [message, setMessage] = useState('');

  useEffect(() => {
    // Seed the form once, from the worker.
    void settings.get().then((view) => {
      setName(view.instanceName);
      // A saved URL that no longer passes the check shows as the default.
      setUrl(checkServerUrl(view.serverUrl).ok ? view.serverUrl : BUILD.serverUrl);
      setProfile(view.defaultProfile);
      setHasToken(view.hasToken);
      setHydrated(true);
    });
  }, [settings]);

  const pattern = useMemo(() => serverPattern(url), [url]);

  if (!hydrated) return null;

  async function save(e: FormEvent) {
    e.preventDefault();
    const checked = checkServerUrl(url);
    if (!checked.ok || !pattern) {
      setMessage(`Server URL: ${checked.ok ? 'not a valid http(s) URL' : checked.reason}.`);
      return;
    }
    // Request first, directly in the click handler: an earlier await can
    // lose the user gesture the browser requires.
    const allowed = await ensureAccess(pattern);
    // A blank token field keeps the saved token (unless the origin changes).
    const res = await settings.update({
      instanceName: name.trim() || BUILD.badge || 'default',
      serverUrl: checked.url,
      defaultProfile: profile.trim(),
      ...(token ? { token } : {}),
    });
    setHasToken(res.settings.hasToken);
    setToken('');
    const notes = [
      allowed
        ? 'Saved.'
        : 'Saved, but access to the server was not granted. Captures will fail until you allow it.',
    ];
    if (res.tokenCleared) {
      notes.push('The server changed, so its old API token was removed: enter the API token for the new server.');
    }
    setMessage(notes.join(' '));
  }

  async function removeToken() {
    const res = await settings.update({ token: '' });
    setHasToken(res.settings.hasToken);
    setToken('');
    setMessage('API token removed.');
  }

  return (
    <main className="wide">
      <h1>
        ctxt options{BUILD.badge && <span className="badge"> {BUILD.badge}</span>}
      </h1>
      <form onSubmit={(e) => void save(e)}>
        <div className="field">
          <label htmlFor="instanceName">Instance name</label>
          <input id="instanceName" value={name} onChange={(e) => setName(e.target.value)} />
        </div>
        <div className="field">
          <label htmlFor="serverUrl">Server URL</label>
          <input
            id="serverUrl"
            type="url"
            required
            value={url}
            onChange={(e) => setUrl(e.target.value)}
          />
          <small>
            {pattern === null ? 'Not a valid http(s) URL.' : <AccessState pattern={pattern} />}
            {` Default for this build: ${BUILD.serverUrl}. Saving asks the browser for access to that server.`}
          </small>
          {url !== BUILD.serverUrl && (
            <button type="button" onClick={() => setUrl(BUILD.serverUrl)}>
              Use default server
            </button>
          )}
        </div>
        <div className="field">
          {/* id is not the storage key: page code never names where the token is kept. */}
          <label htmlFor="token">API token</label>
          <input
            id="token"
            type="password"
            autoComplete="off"
            value={token}
            onChange={(e) => setToken(e.target.value)}
          />
          <small>
            {hasToken && 'An API token is saved. Leave blank to keep it. '}
            Kept in memory until the browser closes: enter it again after a restart. Tied to this server:
            changing the server removes it.
          </small>
          {hasToken && (
            <button type="button" onClick={() => void removeToken()}>
              Remove saved API token
            </button>
          )}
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
