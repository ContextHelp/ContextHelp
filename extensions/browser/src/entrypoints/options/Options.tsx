import { useEffect, useMemo, useState, type FormEvent, type ReactNode } from 'react';
import { serverPattern } from '../../origin';
import { AccessState, ensureAccess, ensureTabsAccess, revokeTabsAccess } from '../../access';
import type { Profile } from '../../api/types';
import { checkServerUrl } from '../../env/server-url';
import { checkSettingsPatch, isLocalhost, parseList, type SettingsFieldsPatch } from '../../models/settings';
import { apiService } from '../../services/api';
import { lookupService, type LookupStatus } from '../../services/contracts';
import { settingsService } from '../../services/settings';
import { BUILD } from '../../settings';
import type { ConnectionState } from '../../worker/settings';
import type { Stance } from '../../models/captures';
import { StancePicker } from '../../ui/composites/StancePicker';
import { Alert } from '../../ui/primitives/alert';
import { Badge } from '../../ui/primitives/badge';
import { Button } from '../../ui/primitives/button';
import { Card, CardContent, CardFooter, CardHeader, CardTitle } from '../../ui/primitives/card';
import { Checkbox } from '../../ui/primitives/checkbox';
import { Input } from '../../ui/primitives/input';
import { Separator } from '../../ui/primitives/separator';
import { Textarea } from '../../ui/primitives/textarea';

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
  defaultHighlightStance: 'Default stance for highlights',
  defaultStance: 'Default stance for other captures',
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

/** The tabs grant was refused when lookups were turned on. */
const TABS_DENIED = 'Lookups stay off: the browser did not allow reading the address of your tabs.';

/** The saved server did not confirm it skips search history for lookups (FR-10). */
const HISTORY_RECORDED =
  'Lookups are off for this server: it does not confirm that it skips search history for them. Update the server.';

/** A label, its control and help text, stacked. */
const Field = ({ children }: { children: ReactNode }) => <div className="grid gap-2 text-sm">{children}</div>;
/** A field's label weight, as the shared field writes it (Autocomplete). */
const LABEL = 'font-medium';
/** Help under a field. */
const Help = ({ children }: { children: ReactNode }) => <p className="text-xs text-muted-foreground">{children}</p>;
/** A checkbox and its label on one line. */
const Check = ({ children }: { children: ReactNode }) => <div className="flex items-center gap-2">{children}</div>;
/** Buttons acting on a field. */
const Actions = ({ children }: { children: ReactNode }) => <div className="flex flex-wrap gap-2">{children}</div>;

const lines = (list: readonly string[]) => list.join('\n');

/** An error's text as a sentence. */
const sentence = (err: unknown) => `${(err as Error).message}`.replace(/\.?$/, '.');

// Settings go through the worker, which alone holds the API token: the page
// learns only whether one is saved, and sends a new one write-only.
export function Options() {
  const settings = useMemo(() => settingsService.get(), []);
  const api = useMemo(() => apiService.get(), []);
  const lookup = useMemo(() => lookupService.get(), []);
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
  const [tabsDenied, setTabsDenied] = useState(false);
  const [lookupStatus, setLookupStatus] = useState<LookupStatus | null>(null);
  const [redact, setRedact] = useState(true);
  const [redactCustom, setRedactCustom] = useState('');
  const [highlightStance, setHighlightStance] = useState<Stance | null>(null);
  const [otherStance, setOtherStance] = useState<Stance | null>(null);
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
      setHighlightStance(view.defaultHighlightStance);
      setOtherStance(view.defaultStance);
      setHasToken(view.hasToken);
      setHydrated(true);
    });
    // Suggestions only: the field stays free text when the list fails.
    api.profiles().then(
      (list) => setProfiles(list),
      () => setProfilesFailed(true),
    );
    // Only to say why lookups are off; nothing shown when it cannot be read.
    lookup.status().then(setLookupStatus, () => setLookupStatus(null));
  }, [settings, api, lookup]);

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
      defaultHighlightStance: highlightStance,
      defaultStance: otherStance,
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
      if (!checked.patch.lookupsEnabled) giveTabsBack();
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

  // Lookups off need no tabs grant: it is given back (the worker forgets
  // every lookup answer when it goes).
  function giveTabsBack() {
    revokeTabsAccess().catch(() => undefined);
  }

  // Turning lookups on asks for the tabs grant first thing in the click,
  // while the browser still counts it as the user's gesture.
  async function toggleLookups(on: boolean) {
    if (!on) {
      setLookups(false);
      setTabsDenied(false);
      giveTabsBack();
      return;
    }
    const granted = await ensureTabsAccess();
    setLookups(granted);
    setTabsDenied(!granted);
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
    <main className="mx-auto flex max-w-lg flex-col gap-4 p-4">
      <form onSubmit={(e) => void save(e)}>
        <Card className="gap-4">
          <CardHeader>
            <CardTitle role="heading" aria-level={1} className="flex items-center gap-2">
              ctxt options
              {BUILD.badge && <Badge variant="secondary">{BUILD.badge}</Badge>}
            </CardTitle>
          </CardHeader>
          <CardContent className="flex flex-col gap-4">
            <Field>
              <label className={LABEL} htmlFor="instanceName">Instance name</label>
              <Input id="instanceName" value={name} onChange={(e) => setName(e.target.value)} />
            </Field>
            <Field>
              <label className={LABEL} htmlFor="serverUrl">Server URL</label>
              <Input id="serverUrl" type="url" required value={url} onChange={(e) => setUrl(e.target.value)} />
              <Help>
                {pattern === null ? 'Not a valid http(s) URL.' : <AccessState pattern={pattern} />}
                {` Default for this build: ${BUILD.serverUrl}. Saving asks the browser for access to that server. In Firefox, that access covers every port on the server's host.`}
              </Help>
              {url !== BUILD.serverUrl && (
                <Actions>
                  <Button type="button" variant="outline" size="sm" onClick={() => setUrl(BUILD.serverUrl)}>
                    Use default server
                  </Button>
                </Actions>
              )}
            </Field>
            <Field>
              {/* id is not the storage key: page code never names where the token is kept. */}
              <label className={LABEL} htmlFor="token">API token</label>
              <Input
                id="token"
                type="password"
                autoComplete="new-password"
                value={token}
                onChange={(e) => setToken(e.target.value)}
              />
              <Help>
                {hasToken && 'An API token is saved. Leave blank to keep it. '}
                Kept in memory until the browser closes: enter it again after a restart. Tied to this server:
                changing the server removes it.
              </Help>
              <Actions>
                {hasToken && (
                  <Button type="button" variant="outline" size="sm" onClick={() => void removeToken()}>
                    Remove saved API token
                  </Button>
                )}
                <Button type="button" variant="outline" size="sm" onClick={() => void testConnection()}>
                  Test connection
                </Button>
              </Actions>
              <Help>
                {url.trim() === savedUrl
                  ? 'Checks that the saved server answers and accepts the saved API token.'
                  : 'Tests the saved server. Save first to test the new server.'}
              </Help>
            </Field>
            <Separator />
            <Field>
              <label className={LABEL} htmlFor="defaultProfile">Default profile (optional)</label>
              <Input id="defaultProfile" list="profiles" value={profile} onChange={(e) => setProfile(e.target.value)} />
              <datalist id="profiles">
                {profiles.map((p) => (
                  <option key={p.slug} value={p.slug}>
                    {p.description}
                  </option>
                ))}
              </datalist>
              {profilesFailed && <Help>Could not load the server's profiles: type the profile name.</Help>}
            </Field>
            <Field>
              <label className={LABEL} htmlFor="defaultPipeline">Default pipeline (optional)</label>
              <Input id="defaultPipeline" value={pipeline} onChange={(e) => setPipeline(e.target.value)} />
              <Help>Leave blank to use the server's default.</Help>
            </Field>
            <Field>
              <label className={LABEL} htmlFor="domainAllow">Only capture on these domains</label>
              <Textarea id="domainAllow" rows={3} value={allow} onChange={(e) => setAllow(e.target.value)} />
              <Help>
                One per line: example.com for that site only, *.example.com for its subdomains only (not
                example.com itself). Leave empty to allow every domain.
              </Help>
            </Field>
            <Field>
              <label className={LABEL} htmlFor="domainDeny">Never capture on these domains</label>
              <Textarea id="domainDeny" rows={3} value={deny} onChange={(e) => setDeny(e.target.value)} />
              <Help>
                Same form, but *.example.com also blocks example.com itself. A domain on both lists is never
                captured. Checked before anything about the page is sent.
              </Help>
            </Field>
            <Separator />
            <Field>
              <span id="defaultHighlightStance" className={LABEL}>{LABELS.defaultHighlightStance}</span>
              <StancePicker value={highlightStance} onChange={setHighlightStance} labelledBy="defaultHighlightStance" />
              <Help>Each new highlight starts with this stance. Pick the selected one again for none.</Help>
            </Field>
            <Field>
              <span id="defaultStance" className={LABEL}>{LABELS.defaultStance}</span>
              <StancePicker value={otherStance} onChange={setOtherStance} labelledBy="defaultStance" />
              <Help>Page, element and note captures start with this stance. Pick the selected one again for none.</Help>
            </Field>
            <Separator />
            <Field>
              <Check>
                <Checkbox
                  id="lookupsEnabled"
                  checked={local && lookups}
                  disabled={!local}
                  onCheckedChange={(v) => void toggleLookups(v === true)}
                />
                <label className={LABEL} htmlFor="lookupsEnabled">Look up the page you are on</label>
              </Check>
              <Help>
                {local
                  ? 'Sends the address of each page you visit to the server to show what you already know about it.'
                  : 'Available only with a server on this computer (localhost): lookups send the address of each page you visit.'}
              </Help>
              {local && url.trim() === savedUrl && lookupStatus === 'history-recorded' && <Help>{HISTORY_RECORDED}</Help>}
              {tabsDenied && <Alert variant="destructive">{TABS_DENIED}</Alert>}
            </Field>
            <Field>
              <Check>
                <Checkbox id="redactEnabled" checked={redact} onCheckedChange={(v) => setRedact(v === true)} />
                <label className={LABEL} htmlFor="redactEnabled">Redact secret-shaped text before sending (best effort)</label>
              </Check>
              <Help>
                Best effort: masks text shaped like AWS keys, GitHub tokens, OpenAI-style sk- keys, bearer tokens,
                US social security numbers and Luhn-checked card numbers, plus your exact text below, in the
                title, note, hints and captured text this extension sends. Not a personal-data filter: names,
                emails and other personal data are not removed. Page addresses are sent as they are, and pages
                the server fetches itself are not covered.
              </Help>
            </Field>
            <Field>
              <label className={LABEL} htmlFor="redactCustom">Also redact this exact text</label>
              <Textarea
                id="redactCustom"
                rows={3}
                value={redactCustom}
                onChange={(e) => setRedactCustom(e.target.value)}
              />
              <Help>
                One entry per line. Each line is matched as exact text, letter for letter. Applied only while
                redaction is on; never sent to the server.
              </Help>
            </Field>
          </CardContent>
          <CardFooter>
            <Button type="submit">Save</Button>
          </CardFooter>
        </Card>
      </form>
      {message && (
        <Alert role={message.kind === 'ok' ? 'status' : 'alert'} variant={message.kind === 'ok' ? 'default' : 'destructive'}>
          {message.text}
        </Alert>
      )}
    </main>
  );
}
