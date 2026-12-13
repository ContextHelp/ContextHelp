import { useEffect, useMemo, useState, type FormEvent } from 'react';
import { usePersisted } from '@exo/adapter-react/storage';
import { serverPattern } from '../../origin';
import { AccessState, ensureAccess } from '../../access';
import { checkServerUrl } from '../../env/server-url';
import { tokenToSave } from '../../server-change';
import { apiToken, BUILD, defaultProfile, instanceName, serverUrl } from '../../settings';

export function Options() {
  const [savedName, setSavedName] = usePersisted(instanceName);
  const [savedUrl, setSavedUrl] = usePersisted(serverUrl);
  const [savedToken, setSavedToken] = usePersisted(apiToken);
  const [savedProfile, setSavedProfile] = usePersisted(defaultProfile);

  const [name, setName] = useState('');
  const [url, setUrl] = useState('');
  const [token, setToken] = useState('');
  const [profile, setProfile] = useState('');
  const [message, setMessage] = useState('');
  const hydrated =
    savedName !== undefined &&
    savedUrl !== undefined && savedToken !== undefined && savedProfile !== undefined;

  useEffect(() => {
    if (!hydrated) return;
    setName(savedName);
    // A saved URL that no longer passes the check shows as the default.
    setUrl(checkServerUrl(savedUrl).ok ? savedUrl : BUILD.serverUrl);
    setToken(savedToken);
    setProfile(savedProfile);
    // Seed the form once, when storage has hydrated.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [hydrated]);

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
    const next = tokenToSave({ url: savedUrl ?? '', token: savedToken ?? '' }, { url: checked.url, token });
    await setSavedName(name.trim() || BUILD.badge || 'default');
    await setSavedUrl(checked.url);
    await setSavedToken(next.token);
    await setSavedProfile(profile.trim());
    setToken(next.token);
    const notes = [
      allowed
        ? 'Saved.'
        : 'Saved, but access to the server was not granted. Captures will fail until you allow it.',
    ];
    if (next.cleared) {
      notes.push('The server changed, so its old API token was removed: enter the API token for the new server.');
    }
    setMessage(notes.join(' '));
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
