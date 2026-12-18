import { useState } from 'react';
import { AccessState, ensureAccess, revokeTabsAccess } from '../../access';
import { checkSettingsPatch, isLocalhost } from '../../models/settings';
import { serverPattern } from '../../origin';
import { settingsService } from '../../services/settings';
import { BUILD } from '../../settings';
import { Field, FieldHelp, FieldLabel } from '../../ui/composites/Field';
import { Alert } from '../../ui/primitives/alert';
import { Button } from '../../ui/primitives/button';
import { Input } from '../../ui/primitives/input';
import type { ConnectionState, SettingsView } from '../../worker/settings';
import { SettingsPage } from './SettingsPage';
import { LABELS, reasonText, sentence, useFieldState, valueOf, type FieldKey, type Message } from './shared';

/** The visible message per connection state, beside "Test connection". */
const CONNECTION: Record<ConnectionState, string> = {
  connected: 'Connected: the server answered and accepted the API token.',
  unreachable:
    'Unreachable: cannot reach the server. Check the URL, that the server is running, and that this extension is allowed to access it.',
  'no-access': 'No access: this extension is not allowed to access the server. Save to ask the browser for access.',
  unauthorized:
    'Unauthorized: the server rejected the API token, or the token may not list profiles. Enter a valid API token and save.',
  error: 'Server error: the server answered with an error. Check the URL and that the server is up to date.',
};

/** The field a failed connection test marks, and the message under it. */
const CONNECTION_FIELD: Partial<Record<ConnectionState, [FieldKey, string]>> = {
  unreachable: ['serverUrl', 'Cannot reach this server.'],
  'no-access': ['serverUrl', 'This extension is not allowed to access this server.'],
  unauthorized: ['token', 'The server rejected this API token.'],
  error: ['serverUrl', 'This server answered with an error.'],
};

/** A typed server URL that fails the check: nothing is tested. */
const NOT_TESTED = 'Not tested: the server URL is not valid.';
const SAVE_SERVER_FIRST = 'Save the server address first.';
/** The worker clears both when the server's origin changes. */
const ORIGIN_CLEARS = 'Saving a different server clears the default profile and pipeline: choose them again in Defaults.';

const FIELDS = ['instanceName', 'serverUrl'] as const;
const ORDER: readonly FieldKey[] = ['instanceName', 'serverUrl', 'token'];

/** Scheme, host and port of `url`; empty if it does not parse. */
function originOf(url: string): string {
  try {
    const { origin } = new URL(url.trim());
    return origin === 'null' ? '' : origin;
  } catch {
    return '';
  }
}

/**
 * The server this extension sends to: its local name, address and API
 * token, Test connection and Forget token. Settings go through the worker,
 * which alone holds the token: the page learns only whether one is saved,
 * and sends a new one write-only.
 */
export function ServerPage({ view, onSaved, onBack }: { view: SettingsView; onSaved: (v: SettingsView) => void; onBack: () => void }) {
  const settings = settingsService.get();
  const f = useFieldState(view, FIELDS, ORDER);
  const savedUrl = valueOf(view, 'serverUrl', '');
  const loadedName = valueOf(view, 'instanceName', '');
  const [name, setName] = useState(loadedName);
  const [url, setUrl] = useState(savedUrl);
  const [token, setToken] = useState('');
  const [connMessage, setConnMessage] = useState<Message>(null);
  const [message, setMessage] = useState<Message>(null);

  const serverLive = f.live('serverUrl');
  const pattern = serverPattern(url);
  const dirty = name !== loadedName || url !== savedUrl || token !== '' || f.anyEntered;
  const originChanged = serverLive && (f.failed.serverUrl !== undefined || originOf(url) !== originOf(savedUrl));

  function cancel() {
    setName(loadedName);
    setUrl(savedUrl);
    setToken('');
    setMessage(null);
    f.clear();
  }

  function changeUrl(next: string) {
    setUrl(next);
    f.edited('serverUrl');
  }

  async function save() {
    setConnMessage(null);
    const checked = checkSettingsPatch(serverLive ? { serverUrl: url } : {});
    if (!checked.ok || (serverLive && !pattern)) {
      const reason = checked.ok ? 'not a valid http(s) URL' : checked.reason;
      const field = checked.ok ? 'serverUrl' : checked.field;
      setMessage(null);
      f.markInvalid({ [field]: reasonText(reason) }, { save: true });
      return;
    }
    // Request first, directly in the click handler: an earlier await can
    // lose the user gesture the browser requires.
    const allowed = serverLive && pattern ? await ensureAccess(pattern) : true;
    // Lookups go only to a server on this computer: off with any other.
    const lookupsOff = serverLive && !isLocalhost(url) && view.lookupsEnabled.status === 'ok';
    try {
      // A blank token field keeps the saved token (unless the origin changes).
      const res = await settings.update({
        ...checked.patch,
        ...(f.live('instanceName') ? { instanceName: name.trim() || BUILD.badge || 'default' } : {}),
        ...(token && serverLive ? { token } : {}),
        ...(lookupsOff ? { lookupsEnabled: false } : {}),
      });
      if (lookupsOff) revokeTabsAccess().catch(() => undefined);
      const notes = [
        allowed ? 'Saved.' : 'Saved, but access to the server was not granted. Captures will fail until you allow it.',
      ];
      if (res.tokenCleared) {
        notes.push('The server changed, so its old API token was removed: enter the API token for the new server.');
      }
      setToken('');
      setName(valueOf(res.settings, 'instanceName', ''));
      setUrl(valueOf(res.settings, 'serverUrl', ''));
      f.clear();
      setMessage({ kind: 'ok', text: notes.join(' ') });
      onSaved(res.settings);
    } catch (err) {
      setMessage({ kind: 'error', text: `Not saved: ${sentence(err)}` });
    }
  }

  async function forgetToken() {
    const res = await settings.update({ token: '' });
    // Forget token goes with the token: focus moves to Test connection.
    f.focusAfter('test-connection');
    setToken('');
    setConnMessage({ kind: 'ok', text: 'API token forgotten.' });
    onSaved(res.settings);
  }

  /** Show a test's state beside the button, and mark the field it points at. */
  function tested(state: ConnectionState) {
    setConnMessage({ kind: state === 'connected' ? 'ok' : 'error', text: CONNECTION[state] });
    const mark = CONNECTION_FIELD[state];
    if (mark) f.markInvalid({ [mark[0]]: mark[1] });
    else f.setErrors({});
  }

  async function testConnection() {
    setMessage(null);
    // A typed server URL that fails the check is marked, not tested.
    const typed = serverLive ? checkSettingsPatch({ serverUrl: url }) : null;
    if (typed && !typed.ok) {
      setConnMessage({ kind: 'error', text: NOT_TESTED });
      f.markInvalid({ serverUrl: reasonText(typed.reason) });
      return;
    }
    const savedPattern = serverPattern(savedUrl);
    // Ask before any other await, like Save.
    if (savedPattern && !(await ensureAccess(savedPattern))) {
      tested('no-access');
      return;
    }
    try {
      tested(await settings.testConnection());
    } catch (err) {
      setConnMessage({ kind: 'error', text: `Could not test the connection: ${sentence(err)}` });
    }
  }

  return (
    <SettingsPage
      title="Servers"
      onBack={onBack}
      onSubmit={save}
      dirty={dirty}
      saveBar={{ invalid: f.errorCount, message, onCancel: cancel }}
    >
      <Field>
        <FieldLabel htmlFor="instanceName">Instance name</FieldLabel>
        <Input
          id="instanceName"
          value={name}
          disabled={!f.live('instanceName')}
          {...f.invalid('instanceName')}
          onChange={(e) => {
            setName(e.target.value);
            f.edited('instanceName');
          }}
        />
        {f.fieldError('instanceName')}
        {f.unreadable('instanceName', LABELS.instanceName)}
      </Field>
      <Field>
        <FieldLabel htmlFor="serverUrl">Server URL</FieldLabel>
        <Input
          id="serverUrl"
          type="url"
          required
          value={url}
          disabled={!serverLive}
          {...f.invalid('serverUrl')}
          onChange={(e) => changeUrl(e.target.value)}
        />
        {f.fieldError('serverUrl')}
        {f.unreadable('serverUrl', LABELS.serverUrl)}
        <FieldHelp>
          {serverLive && (pattern === null ? 'Not a valid http(s) URL.' : <AccessState pattern={pattern} />)}
          {` Default for this build: ${BUILD.serverUrl}. Saving asks the browser for access to that server. In Firefox, that access covers every port on the server's host.`}
        </FieldHelp>
        {originChanged && url.trim() !== '' && <FieldHelp>{ORIGIN_CLEARS}</FieldHelp>}
        {url !== BUILD.serverUrl && (
          <div className="flex flex-wrap gap-2">
            {/* An explicit choice: it enters an unreadable server again. */}
            <Button
              type="button"
              variant="outline"
              size="sm"
              onClick={() => {
                // The button goes once the URL is the default: focus the field.
                f.enter('serverUrl');
                changeUrl(BUILD.serverUrl);
              }}
            >
              Use default server
            </Button>
          </div>
        )}
      </Field>
      <Field>
        {/* id is not the storage key: page code never names where the token is kept. */}
        <FieldLabel htmlFor="token">API token</FieldLabel>
        <Input
          id="token"
          type="password"
          autoComplete="new-password"
          value={token}
          disabled={!serverLive}
          {...f.invalid('token', 'token-help')}
          onChange={(e) => {
            setToken(e.target.value);
            f.edited('token');
          }}
        />
        {f.fieldError('token')}
        {!serverLive && <FieldHelp>{SAVE_SERVER_FIRST}</FieldHelp>}
        <FieldHelp id="token-help">
          {view.hasToken && 'An API token is saved. Leave blank to keep it. '}
          Saved on this computer in the browser profile, unencrypted, and kept across browser restarts. Tied to this
          server: changing the server removes it. Forget token removes it from the extension, but copies can stay on
          disk until the browser compacts its files: if this profile may have been copied, revoke the key on the server.
        </FieldHelp>
        <div className="flex flex-wrap gap-2">
          {view.hasToken && (
            <Button type="button" variant="outline" size="sm" onClick={() => void forgetToken()}>
              Forget token
            </Button>
          )}
          <Button
            id="test-connection"
            type="button"
            variant="outline"
            size="sm"
            aria-describedby="connection-result"
            onClick={() => void testConnection()}
          >
            Test connection
          </Button>
        </div>
        {/* Always present, so a result put in it is announced; a failure is an alert of its own. */}
        <div id="connection-result" role="status" className="flex min-w-0 flex-col">
          {connMessage && (
            <Alert role={connMessage.kind === 'ok' ? 'none' : 'alert'} variant={connMessage.kind === 'ok' ? 'default' : 'destructive'}>
              {connMessage.text}
            </Alert>
          )}
        </div>
        <FieldHelp>
          {url.trim() === savedUrl
            ? 'Checks that the saved server answers and accepts the saved API token.'
            : 'Tests the saved server. Save first to test the new server.'}
        </FieldHelp>
      </Field>
    </SettingsPage>
  );
}
