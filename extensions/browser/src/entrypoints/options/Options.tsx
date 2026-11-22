import { useEffect, useMemo, useState, type FormEvent } from 'react';
import { usePersisted } from '@exo/adapter-react/storage';
import { serverPattern } from '../../origin';
import { AccessState, ensureAccess } from '../../env/access.generated';
import { isAllowedServer } from '../../env/definitions';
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
    // A saved URL this build no longer allows shows as the default.
    setUrl(isAllowedServer(savedUrl, BUILD) ? savedUrl : BUILD.serverUrl);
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
    if (!isAllowedServer(url, BUILD)) {
      setMessage(`This build only talks to ${BUILD.serverUrl}.`);
      return;
    }
    // Request first, directly in the click handler: an earlier await can
    // lose the user gesture the browser requires.
    const allowed = await ensureAccess(pattern);
    await setSavedName(name.trim() || BUILD.badge || 'default');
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
            readOnly={!BUILD.customServer}
            onChange={(e) => setUrl(e.target.value)}
          />
          <small>
            {pattern === null ? 'Not a valid http(s) URL.' : <AccessState pattern={pattern} />}
            {BUILD.customServer
              ? ` Default for this build: ${BUILD.serverUrl}. Another server asks for browser access when you save.`
              : ' This build only talks to its own server.'}
          </small>
          {BUILD.customServer && url !== BUILD.serverUrl && (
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
