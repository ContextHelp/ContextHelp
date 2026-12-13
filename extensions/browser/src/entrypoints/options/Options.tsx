import { useEffect, useMemo, useState, type FormEvent } from 'react';
import { serverPattern } from '../../origin';
import { AccessState, ensureAccess } from '../../access';
import type { Profile } from '../../api/types';
import { checkServerUrl } from '../../env/server-url';
import { checkSettingsPatch, isLocalhost, parseList, type SettingsFieldsPatch } from '../../models/settings';
import { apiService } from '../../services/api';
import { settingsService } from '../../services/settings';
import { BUILD } from '../../settings';
import type { ConnectionState } from '../../worker/settings';

/** Field names as the form labels them, for validation messages. */
const LABELS: Record<keyof SettingsFieldsPatch, string> = {
  instanceName: 'Instance name',
  serverUrl: 'Server URL',
  token: 'API token',
  defaultProfile: 'Default profile',
  defaultPipeline: 'Default pipeline',
  domainAllow: 'Only capture on these domains',
  domainDeny: 'Never capture on these domains',
  lookupsEnabled: 'Look up the page you are on',
  redactEnabled: 'Redact secret-shaped text before sending (best effort)',
  redactCustom: 'Also redact this exact text',
};

/** FR-15: the visible message per connection state. */
const CONNECTION: Record<ConnectionState, string> = {
  connected: 'Connected: the server answered and accepted the API token.',
  unreachable:
    'Unreachable: cannot reach the server. Check the URL, that the server is running, and that this extension is allowed to access it.',
  unauthorized:
    'Unauthorized: the server rejected the API token, or the token may not list profiles. Enter a valid API token and save.',
};

type Message = { kind: 'ok' | 'error'; text: string } | null;

const lines = (list: readonly string[]) => list.join('\n');

/** An error's text as a sentence. */
const sentence = (err: unknown) => `${(err as Error).message}`.replace(/\.?$/, '.');

// Settings go through the worker, which alone holds the API token: the page
// learns only whether one is saved, and sends a new one write-only.
export function Options() {
  const settings = useMemo(() => settingsService.get(), []);
  const api = useMemo(() => apiService.get(), []);
  const [hydrated, setHydrated] = useState(false);
  const [hasToken, setHasToken] = useState(false);
  const [savedUrl, setSavedUrl] = useState('');
  const [name, setName] = useState('');
  const [url, setUrl] = useState('');
  const [token, setToken] = useState('');
  const [profile, setProfile] = useState('');
  const [pipeline, setPipeline] = useState('');
  const [allow, setAllow] = useState('');
  const [deny, setDeny] = useState('');
  const [lookups, setLookups] = useState(false);
  const [redact, setRedact] = useState(true);
  const [redactCustom, setRedactCustom] = useState('');
  const [profiles, setProfiles] = useState<Profile[]>([]);
  const [profilesFailed, setProfilesFailed] = useState(false);
  const [message, setMessage] = useState<Message>(null);

  useEffect(() => {
    // Seed the form once, from the worker.
    void settings.get().then((view) => {
      setName(view.instanceName);
      // A saved URL that no longer passes the check shows as the default.
      const shown = checkServerUrl(view.serverUrl).ok ? view.serverUrl : BUILD.serverUrl;
      setUrl(shown);
      setSavedUrl(shown);
      setProfile(view.defaultProfile);
      setPipeline(view.defaultPipeline);
      setAllow(lines(view.domainAllow));
      setDeny(lines(view.domainDeny));
      setLookups(view.lookupsEnabled);
      setRedact(view.redactEnabled);
      setRedactCustom(lines(view.redactCustom));
      setHasToken(view.hasToken);
      setHydrated(true);
    });
    // Suggestions only: the field stays free text when the list fails.
    api.profiles().then(
      (list) => setProfiles(list),
      () => setProfilesFailed(true),
    );
  }, [settings, api]);

  const pattern = useMemo(() => serverPattern(url), [url]);
  const local = isLocalhost(url);

  if (!hydrated) return null;

  async function save(e: FormEvent) {
    e.preventDefault();
    const checked = checkSettingsPatch({
      serverUrl: url,
      defaultProfile: profile,
      defaultPipeline: pipeline,
      domainAllow: parseList(allow),
      domainDeny: parseList(deny),
      // Off while the server is not local (FR-13).
      lookupsEnabled: local && lookups,
      redactEnabled: redact,
      redactCustom: parseList(redactCustom),
    });
    if (!checked.ok || !pattern) {
      const reason = checked.ok ? 'not a valid http(s) URL' : checked.reason;
      setMessage({ kind: 'error', text: `${LABELS[checked.ok ? 'serverUrl' : checked.field]}: ${reason}.` });
      return;
    }
    // Request first, directly in the click handler: an earlier await can
    // lose the user gesture the browser requires.
    const allowed = await ensureAccess(pattern);
    try {
      // A blank token field keeps the saved token (unless the origin changes).
      const res = await settings.update({
        ...checked.patch,
        instanceName: name.trim() || BUILD.badge || 'default',
        ...(token ? { token } : {}),
      });
      setHasToken(res.settings.hasToken);
      setSavedUrl(res.settings.serverUrl);
      setToken('');
      const notes = [
        allowed
          ? 'Saved.'
          : 'Saved, but access to the server was not granted. Captures will fail until you allow it.',
      ];
      if (res.tokenCleared) {
        notes.push('The server changed, so its old API token was removed: enter the API token for the new server.');
      }
      setMessage({ kind: 'ok', text: notes.join(' ') });
    } catch (err) {
      setMessage({ kind: 'error', text: `Not saved: ${sentence(err)}` });
    }
  }

  async function removeToken() {
    const res = await settings.update({ token: '' });
    setHasToken(res.settings.hasToken);
    setToken('');
    setMessage({ kind: 'ok', text: 'API token removed.' });
  }

  async function testConnection() {
    const savedPattern = serverPattern(savedUrl);
    // Ask before any other await, like Save.
    if (savedPattern && !(await ensureAccess(savedPattern))) {
      setMessage({ kind: 'error', text: CONNECTION.unreachable });
      return;
    }
    try {
      const state = await settings.testConnection();
      setMessage({ kind: state === 'connected' ? 'ok' : 'error', text: CONNECTION[state] });
    } catch (err) {
      setMessage({ kind: 'error', text: `Could not test the connection: ${sentence(err)}` });
    }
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
            {` Default for this build: ${BUILD.serverUrl}. Saving asks the browser for access to that server. In Firefox, that access covers every port on the server's host.`}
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
            autoComplete="new-password"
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
          <button type="button" onClick={() => void testConnection()}>
            Test connection
          </button>
          <small>
            {url.trim() === savedUrl
              ? 'Checks that the saved server answers and accepts the saved API token.'
              : 'Tests the saved server. Save first to test the new server.'}
          </small>
        </div>
        <div className="field">
          <label htmlFor="defaultProfile">Default profile (optional)</label>
          <input
            id="defaultProfile"
            list="profiles"
            value={profile}
            onChange={(e) => setProfile(e.target.value)}
          />
          <datalist id="profiles">
            {profiles.map((p) => (
              <option key={p.slug} value={p.slug}>
                {p.description}
              </option>
            ))}
          </datalist>
          {profilesFailed && <small>Could not load the server's profiles: type the profile name.</small>}
        </div>
        <div className="field">
          <label htmlFor="defaultPipeline">Default pipeline (optional)</label>
          <input id="defaultPipeline" value={pipeline} onChange={(e) => setPipeline(e.target.value)} />
          <small>Leave blank to use the server's default.</small>
        </div>
        <div className="field">
          <label htmlFor="domainAllow">Only capture on these domains</label>
          <textarea id="domainAllow" rows={3} value={allow} onChange={(e) => setAllow(e.target.value)} />
          <small>
            One per line: example.com for that site only, *.example.com for its subdomains only (not
            example.com itself). Leave empty to allow every domain.
          </small>
        </div>
        <div className="field">
          <label htmlFor="domainDeny">Never capture on these domains</label>
          <textarea id="domainDeny" rows={3} value={deny} onChange={(e) => setDeny(e.target.value)} />
          <small>
            Same form, but *.example.com also blocks example.com itself. A domain on both lists is never
            captured. Checked before anything about the page is sent.
          </small>
        </div>
        <div className="field">
          <label className="check">
            <input
              type="checkbox"
              checked={local && lookups}
              disabled={!local}
              onChange={(e) => setLookups(e.target.checked)}
            />
            Look up the page you are on
          </label>
          <small>
            {local
              ? 'Sends the address of each page you visit to the server to show what you already know about it.'
              : 'Available only with a server on this computer (localhost): lookups send the address of each page you visit.'}
          </small>
        </div>
        <div className="field">
          <label className="check">
            <input type="checkbox" checked={redact} onChange={(e) => setRedact(e.target.checked)} />
            Redact secret-shaped text before sending (best effort)
          </label>
          <small>
            Best effort: masks text shaped like AWS keys, GitHub tokens, OpenAI-style sk- keys, bearer tokens,
            US social security numbers and Luhn-checked card numbers, plus your exact text below, in the
            title, note, hints and captured text this extension sends. Not a personal-data filter: names,
            emails and other personal data are not removed. Page addresses are sent as they are, and pages
            the server fetches itself are not covered.
          </small>
        </div>
        <div className="field">
          <label htmlFor="redactCustom">Also redact this exact text</label>
          <textarea
            id="redactCustom"
            rows={3}
            value={redactCustom}
            onChange={(e) => setRedactCustom(e.target.value)}
          />
          <small>
            One entry per line. Each line is matched as exact text, letter for letter. Applied only while
            redaction is on; never sent to the server.
          </small>
        </div>
        <button type="submit">Save</button>
      </form>
      {message && <p role={message.kind === 'ok' ? 'status' : 'alert'}>{message.text}</p>}
    </main>
  );
}
