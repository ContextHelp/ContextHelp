import { useEffect, useMemo, useRef, useState, type FormEvent, type ReactNode } from 'react';
import { RatingAppearancePicker } from '@exo/adapter-react/rating';
import type { AppearancePreference } from '@exo/rating';
import { serverPattern } from '../../origin';
import { AccessState, ensureAccess, ensureTabsAccess, revokeTabsAccess } from '../../access';
import type { Profile } from '../../api/types';
import {
  UNAVAILABLE_TEXT,
  checkSettingsPatch,
  isLocalhost,
  parseList,
  type FieldCause,
  type SettingsFieldsPatch,
  type StoredSettings,
} from '../../models/settings';
import { apiService } from '../../services/api';
import { lookupService, type LookupStatus } from '../../services/contracts';
import { settingsService } from '../../services/settings';
import { BUILD } from '../../settings';
import type { ConnectionState, SettingsView } from '../../worker/settings';
import type { Stance } from '../../models/captures';
import type { OpenIn } from '../../open-in';
import type { RedactPreset } from '../../redact/presets';
import { STANCE_ITEMS, StancePicker, StanceStyleProvider, ensureRatingStyles } from '../../ui/composites/StancePicker';
import {
  STANCE_PICKED_ITEM,
  STANCE_STYLES,
  STANCE_STYLE_DEFAULT,
  STANCE_STYLE_LABEL,
  isStanceStyle,
  type StanceStyle,
} from '../../ui/stance';
import { Alert } from '../../ui/primitives/alert';
import { Badge } from '../../ui/primitives/badge';
import { Button } from '../../ui/primitives/button';
import { Card, CardContent, CardFooter, CardHeader, CardTitle } from '../../ui/primitives/card';
import { Checkbox } from '../../ui/primitives/checkbox';
import { Input } from '../../ui/primitives/input';
import { Separator } from '../../ui/primitives/separator';
import { Textarea } from '../../ui/primitives/textarea';
import { ToggleGroup, ToggleGroupItem } from '../../ui/primitives/toggle-group';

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
  redactPreset: 'Redact secret-shaped text before sending (best effort)',
  redactCustom: 'Also redact this exact text',
  defaultHighlightStance: 'Default stance for highlights',
  defaultStance: 'Default stance for other captures',
  openIn: 'Open ctxt in',
  stanceStyle: 'Stance style',
  reviewQueued: 'Review queued captures after a server change',
};

/** The "Open ctxt in" choices, in the order shown. */
const OPEN_IN_LABELS: Record<OpenIn, string> = { panel: 'Side panel', window: 'Window' };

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

type Message = { kind: 'ok' | 'error'; text: string } | null;

/** A field the form can mark invalid: its id is its name. */
type FieldKey = keyof SettingsFieldsPatch;

/** The fields marked invalid, each with its message. */
type FieldErrors = Partial<Record<FieldKey, string>>;

/** The order fields appear in, for focusing the first one marked. */
const FIELD_ORDER: readonly FieldKey[] = ['instanceName', 'serverUrl', 'token', 'defaultProfile', 'defaultPipeline', 'domainAllow', 'domainDeny', 'redactCustom'];

/** A check's reason as a sentence: capital first, full stop last. */
const reasonText = (reason: string) => `${reason.charAt(0).toUpperCase()}${reason.slice(1)}`.replace(/\.?$/, '.');

/** The tabs grant was refused when lookups were turned on. */
const TABS_DENIED = 'Lookups stay off: the browser did not allow reading the address of your tabs.';

/** The saved server did not confirm it skips search history for lookups. */
const HISTORY_RECORDED =
  'Lookups are off for this server: it does not confirm that it skips search history for them. Update the server.';

type FieldName = keyof StoredSettings;

/** The fixed message for a setting the worker could not read. */
function unreadableText(f: FieldName): string {
  switch (f) {
    case 'domainAllow':
    case 'domainDeny':
      return UNAVAILABLE_TEXT.domainLists;
    case 'serverUrl':
      return UNAVAILABLE_TEXT.serverUrl;
    case 'redactPreset':
    case 'redactCustom':
      return UNAVAILABLE_TEXT.redaction;
    case 'defaultProfile':
      return UNAVAILABLE_TEXT.defaultProfile;
    case 'defaultPipeline':
      return UNAVAILABLE_TEXT.defaultPipeline;
    default:
      return 'This setting could not be read.';
  }
}

/** Scheme, host and port of `url`; empty if it does not parse. */
function originOf(url: string): string {
  try {
    const { origin } = new URL(url.trim());
    return origin === 'null' ? '' : origin;
  } catch {
    return '';
  }
}

const SAVE_SERVER_FIRST = 'Save the server address first.';
const ORIGIN_HELP = (what: 'profile' | 'pipeline') =>
  `Changing the server clears the default ${what}. Enter one for the new server, or leave it empty to use that server's default.`;

/**
 * The Stance style field's choice, in the shape the shared appearance
 * picker edits: the form's own value, sent with Save like every field here.
 * `value` is the form's; a pick calls `onPick`.
 */
function useFormStanceStyle(value: StanceStyle, onPick: (style: StanceStyle) => void): AppearancePreference {
  const pick = useRef(onPick);
  pick.current = onPick;
  const pref = useMemo(() => {
    let current: string = value;
    const listeners = new Set<(style: string) => void>();
    return {
      id: 'stance',
      default: STANCE_STYLE_DEFAULT,
      appearances: STANCE_STYLES,
      userChoice: true,
      get: () => current,
      async set(next: string) {
        if (!isStanceStyle(next)) throw new RangeError(`not a stance style: ${next}`);
        current = next;
        pick.current(next);
      },
      subscribe(fn: (style: string) => void) {
        listeners.add(fn);
        return () => void listeners.delete(fn);
      },
      /** The form's value changed (seeded from the worker): the picker follows. */
      show(next: string) {
        if (next === current) return;
        current = next;
        for (const fn of [...listeners]) fn(next);
      },
    };
    // One preference for the form's life; `show` carries later values.
  }, []);
  useEffect(() => pref.show(value), [pref, value]);
  return pref;
}

/** The style choices wrap in a narrow panel. */
const STYLE_PICKER_CLASSES = { root: 'flex-wrap' };

/** The control's stylesheet in the page or shadow root the field renders in (as a stance picker does). */
function RatingStyles({ children }: { children: ReactNode }) {
  const ref = useRef<HTMLDivElement>(null);
  useEffect(() => {
    if (ref.current) ensureRatingStyles(ref.current);
  }, []);
  return (
    <div ref={ref} className="contents">
      {children}
    </div>
  );
}

/** A label, its control and help text, stacked. */
const Field = ({ children }: { children: ReactNode }) => <div className="grid gap-2 text-sm">{children}</div>;
/** A field's label weight, as the shared field writes it (Autocomplete). */
const LABEL = 'font-medium';
/** Help under a field. */
const Help = ({ id, children }: { id?: string; children: ReactNode }) => (
  <p id={id} className="text-xs text-muted-foreground">
    {children}
  </p>
);
/** A checkbox and its label on one line. */
const Check = ({ children }: { children: ReactNode }) => <div className="flex items-center gap-2">{children}</div>;
/** Buttons acting on a field. */
const Actions = ({ children }: { children: ReactNode }) => <div className="flex flex-wrap gap-2">{children}</div>;

const lines = (list: readonly string[]) => list.join('\n');

/** An error's text as a sentence. */
const sentence = (err: unknown) => `${(err as Error).message}`.replace(/\.?$/, '.');

/**
 * The options view: the options page mounts it, and the side panel shows
 * it in place of the capture form. Its width comes from the container.
 *
 * Settings go through the worker, which alone holds the API token: the
 * view learns only whether one is saved, and sends a new one write-only.
 */
export function OptionsForm() {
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
  const [redact, setRedact] = useState<RedactPreset>('default');
  const [redactCustom, setRedactCustom] = useState('');
  const [highlightStance, setHighlightStance] = useState<Stance | null>(null);
  const [otherStance, setOtherStance] = useState<Stance | null>(null);
  const [openIn, setOpenIn] = useState<OpenIn | null>(null);
  const [stanceStyle, setStanceStyle] = useState<StanceStyle>(STANCE_STYLE_DEFAULT);
  const stylePref = useFormStanceStyle(stanceStyle, setStanceStyle);
  const [profiles, setProfiles] = useState<Profile[]>([]);
  const [profilesFailed, setProfilesFailed] = useState(false);
  // Each result beside the button that asked for it: Test connection (and
  // Forget token) above, Save below.
  const [connMessage, setConnMessageState] = useState<Message>(null);
  const [saveMessage, setSaveMessageState] = useState<Message>(null);
  const [errors, setErrors] = useState<FieldErrors>({});
  // Settings the worker could not read: shown empty, with no value to send back.
  const [failed, setFailed] = useState<Partial<Record<FieldName, FieldCause>>>({});
  // Failed settings the user chose to enter again ("Enter a new value", "Use default server").
  const [entered, setEntered] = useState<ReadonlySet<FieldName>>(new Set());
  // Profile and pipeline typed after the server's origin changed; null: untouched.
  const [newProfile, setNewProfile] = useState<string | null>(null);
  const [newPipeline, setNewPipeline] = useState<string | null>(null);

  /** Fill the form from the worker's view: only the settings it could read. */
  function seed(view: SettingsView) {
    const causes: Partial<Record<FieldName, FieldCause>> = {};
    const value = <K extends FieldName>(f: K, fallback: StoredSettings[K]): StoredSettings[K] => {
      const v = view[f];
      if (v.status === 'ok') return v.value as StoredSettings[K];
      causes[f] = v.status;
      return fallback;
    };
    setName(value('instanceName', ''));
    const server = value('serverUrl', '');
    setUrl(server);
    setSavedUrl(server);
    setProfile(value('defaultProfile', ''));
    setPipeline(value('defaultPipeline', ''));
    setAllow(lines(value('domainAllow', [])));
    setDeny(lines(value('domainDeny', [])));
    // Lookups read as failed while the server does; the server's message covers both.
    const lookupsView = view.lookupsEnabled;
    setLookups(lookupsView.status === 'ok' && lookupsView.value);
    if (lookupsView.status !== 'ok' && view.serverUrl.status === 'ok') causes.lookupsEnabled = lookupsView.status;
    setRedact(value('redactPreset', 'default'));
    setRedactCustom(lines(value('redactCustom', [])));
    setHighlightStance(value('defaultHighlightStance', null));
    setOtherStance(value('defaultStance', null));
    // Unreadable: nothing chosen, nothing to send back.
    const open = view.openIn;
    setOpenIn(open.status === 'ok' ? open.value : null);
    if (open.status !== 'ok') causes.openIn = open.status;
    setStanceStyle(view.stanceStyle);
    setHasToken(view.hasToken);
    setFailed(causes);
    setEntered(new Set());
    setNewProfile(null);
    setNewPipeline(null);
  }

  useEffect(() => {
    // Seed the form once, from the worker.
    void settings.get().then((view) => {
      seed(view);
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

  // One result at a time: a new one replaces the other button's.
  const setConnMessage = (m: Message) => {
    setSaveMessageState(null);
    setConnMessageState(m);
  };
  const setSaveMessage = (m: Message) => {
    setConnMessageState(null);
    setSaveMessageState(m);
  };
  /** Mark `next` invalid, replacing every mark, and focus the first. */
  function markInvalid(next: FieldErrors) {
    setErrors(next);
    const first = FIELD_ORDER.find((f) => next[f] !== undefined);
    if (first) document.getElementById(first)?.focus();
  }
  /** An edited field is no longer marked. */
  const edited = (f: FieldKey) => setErrors((prev) => (prev[f] === undefined ? prev : { ...prev, [f]: undefined }));
  /** aria-invalid and the message a marked field is described by. */
  const invalid = (f: FieldKey) => (errors[f] === undefined ? {} : { 'aria-invalid': true, 'aria-describedby': `${f}-error` });
  const fieldError = (f: FieldKey) =>
    errors[f] === undefined ? null : (
      <p id={`${f}-error`} className="text-xs text-destructive">
        {errors[f]}
      </p>
    );
  /** A result, beside the button it describes: polite for success, an alert for a failure. */
  const result = (id: string, m: Message) => (
    <div id={id} className="contents">
      {m && (
        <Alert role={m.kind === 'ok' ? 'status' : 'alert'} variant={m.kind === 'ok' ? 'default' : 'destructive'}>
          {m.text}
        </Alert>
      )}
    </div>
  );

  /** A setting the form may show and send: read by the worker, or entered again. */
  const live = (f: FieldName) => failed[f] === undefined || entered.has(f);
  const enter = (f: FieldName) => setEntered((prev) => new Set(prev).add(f));
  const serverLive = live('serverUrl');
  // The typed server is on another origin than the saved one (an unreadable saved one counts).
  const originChanged = serverLive && (failed.serverUrl !== undefined || originOf(url) !== originOf(savedUrl));
  const shownProfile = originChanged ? (newProfile ?? '') : live('defaultProfile') ? profile : '';
  const shownPipeline = originChanged ? (newPipeline ?? '') : live('defaultPipeline') ? pipeline : '';

  function changeUrl(next: string) {
    setUrl(next);
    edited('serverUrl');
    // Back on the saved origin: the loaded profile and pipeline again.
    if (failed.serverUrl === undefined && originOf(next) === originOf(savedUrl)) {
      setNewProfile(null);
      setNewPipeline(null);
    }
  }

  /** The note under a setting the worker could not read, and the way to enter it again. */
  const unreadable = (field: FieldName, label: string) =>
    live(field) ? null : (
      <>
        <Alert variant="destructive">{unreadableText(field)}</Alert>
        <Actions>
          <Button type="button" variant="outline" size="sm" aria-label={`Enter a new value: ${label}`} onClick={() => enter(field)}>
            Enter a new value
          </Button>
        </Actions>
      </>
    );

  async function save(e: FormEvent) {
    e.preventDefault();
    // Only what the form can show goes in: a setting the worker could not
    // read is left out until the user enters it again.
    const fields: SettingsFieldsPatch = {
      ...(serverLive ? { serverUrl: url } : {}),
      ...(originChanged
        ? { ...(newProfile !== null ? { defaultProfile: newProfile } : {}), ...(newPipeline !== null ? { defaultPipeline: newPipeline } : {}) }
        : { ...(live('defaultProfile') ? { defaultProfile: profile } : {}), ...(live('defaultPipeline') ? { defaultPipeline: pipeline } : {}) }),
      ...(live('domainAllow') ? { domainAllow: parseList(allow) } : {}),
      ...(live('domainDeny') ? { domainDeny: parseList(deny) } : {}),
      // Off while the server is not local.
      ...(serverLive && live('lookupsEnabled') ? { lookupsEnabled: local && lookups } : {}),
      ...(live('redactPreset') ? { redactPreset: redact } : {}),
      ...(live('redactCustom') ? { redactCustom: parseList(redactCustom) } : {}),
      ...(live('defaultHighlightStance') ? { defaultHighlightStance: highlightStance } : {}),
      ...(live('defaultStance') ? { defaultStance: otherStance } : {}),
      ...(live('openIn') && openIn !== null ? { openIn } : {}),
      stanceStyle,
    };
    const checked = checkSettingsPatch(fields);
    if (!checked.ok || (serverLive && !pattern)) {
      const reason = checked.ok ? 'not a valid http(s) URL' : checked.reason;
      const f = checked.ok ? 'serverUrl' : checked.field;
      setSaveMessage({ kind: 'error', text: `${LABELS[f]}: ${reason}.` });
      markInvalid({ [f]: reasonText(reason) });
      return;
    }
    // Request first, directly in the click handler: an earlier await can
    // lose the user gesture the browser requires.
    const allowed = serverLive && pattern ? await ensureAccess(pattern) : true;
    try {
      // A blank token field keeps the saved token (unless the origin changes).
      const res = await settings.update({
        ...checked.patch,
        ...(live('instanceName') ? { instanceName: name.trim() || BUILD.badge || 'default' } : {}),
        ...(token && serverLive ? { token } : {}),
      });
      // Lookups not saved on (off, or unreadable: off in effect) need no tabs grant.
      if (!checked.patch.lookupsEnabled) giveTabsBack();
      seed(res.settings);
      setToken('');
      const notes = [
        allowed
          ? 'Saved.'
          : 'Saved, but access to the server was not granted. Captures will fail until you allow it.',
      ];
      if (res.tokenCleared) {
        notes.push('The server changed, so its old API token was removed: enter the API token for the new server.');
      }
      setErrors({});
      setSaveMessage({ kind: 'ok', text: notes.join(' ') });
    } catch (err) {
      setSaveMessage({ kind: 'error', text: `Not saved: ${sentence(err)}` });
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

  async function forgetToken() {
    const res = await settings.update({ token: '' });
    setHasToken(res.settings.hasToken);
    setToken('');
    setConnMessage({ kind: 'ok', text: 'API token forgotten.' });
  }

  /** Show a test's state beside the button, and mark the field it points at. */
  function tested(state: ConnectionState) {
    setConnMessage({ kind: state === 'connected' ? 'ok' : 'error', text: CONNECTION[state] });
    const mark = CONNECTION_FIELD[state];
    if (mark) markInvalid({ [mark[0]]: mark[1] });
    else setErrors({});
  }

  async function testConnection() {
    // A typed server URL that fails the check is marked, not tested.
    const typed = serverLive ? checkSettingsPatch({ serverUrl: url }) : null;
    if (typed && !typed.ok) {
      setConnMessage({ kind: 'error', text: NOT_TESTED });
      markInvalid({ serverUrl: reasonText(typed.reason) });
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
    // The stance defaults below draw in the style picked here, saved or not.
    <StanceStyleProvider value={stanceStyle}>
      <div className="flex min-w-0 flex-col gap-4">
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
                <Input
                  id="instanceName"
                  value={name}
                  disabled={!live('instanceName')}
                  {...invalid('instanceName')}
                  onChange={(e) => {
                    setName(e.target.value);
                    edited('instanceName');
                  }}
                />
                {fieldError('instanceName')}
                {unreadable('instanceName', LABELS.instanceName)}
              </Field>
              <Field>
                <label className={LABEL} htmlFor="serverUrl">Server URL</label>
                <Input
                  id="serverUrl"
                  type="url"
                  required
                  value={url}
                  disabled={!serverLive}
                  {...invalid('serverUrl')}
                  onChange={(e) => changeUrl(e.target.value)}
                />
                {fieldError('serverUrl')}
                {unreadable('serverUrl', LABELS.serverUrl)}
                <Help>
                  {serverLive && (pattern === null ? 'Not a valid http(s) URL.' : <AccessState pattern={pattern} />)}
                  {` Default for this build: ${BUILD.serverUrl}. Saving asks the browser for access to that server. In Firefox, that access covers every port on the server's host.`}
                </Help>
                {url !== BUILD.serverUrl && (
                  <Actions>
                    {/* An explicit choice: it enters an unreadable server again. */}
                    <Button
                      type="button"
                      variant="outline"
                      size="sm"
                      onClick={() => {
                        enter('serverUrl');
                        changeUrl(BUILD.serverUrl);
                      }}
                    >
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
                  disabled={!serverLive}
                  {...invalid('token')}
                  onChange={(e) => {
                    setToken(e.target.value);
                    edited('token');
                  }}
                />
                {fieldError('token')}
                {!serverLive && <Help>{SAVE_SERVER_FIRST}</Help>}
                <Help>
                  {hasToken && 'An API token is saved. Leave blank to keep it. '}
                  Saved on this computer in the browser profile, unencrypted, and kept across browser restarts. Tied to
                  this server: changing the server removes it. Forget token removes it from the extension, but copies can
                  stay on disk until the browser compacts its files: if this profile may have been copied, revoke the key
                  on the server.
                </Help>
                <Actions>
                  {hasToken && (
                    <Button type="button" variant="outline" size="sm" onClick={() => void forgetToken()}>
                      Forget token
                    </Button>
                  )}
                  <Button
                    type="button"
                    variant="outline"
                    size="sm"
                    aria-describedby="connection-result"
                    onClick={() => void testConnection()}
                  >
                    Test connection
                  </Button>
                </Actions>
                {result('connection-result', connMessage)}
                <Help>
                  {url.trim() === savedUrl
                    ? 'Checks that the saved server answers and accepts the saved API token.'
                    : 'Tests the saved server. Save first to test the new server.'}
                </Help>
              </Field>
              <Separator />
              <Field>
                <label className={LABEL} htmlFor="defaultProfile">Default profile (optional)</label>
                <Input
                  id="defaultProfile"
                  list="profiles"
                  value={shownProfile}
                  disabled={!originChanged && !live('defaultProfile')}
                  placeholder="Server default"
                  {...invalid('defaultProfile')}
                  onChange={(e) => {
                    if (originChanged) setNewProfile(e.target.value);
                    else setProfile(e.target.value);
                    edited('defaultProfile');
                  }}
                />
                {fieldError('defaultProfile')}
                <datalist id="profiles">
                  {profiles.map((p) => (
                    <option key={p.slug} value={p.slug}>
                      {p.description}
                    </option>
                  ))}
                </datalist>
                {!originChanged && unreadable('defaultProfile', LABELS.defaultProfile)}
                {originChanged && <Help>{ORIGIN_HELP('profile')}</Help>}
                {profilesFailed && <Help>Could not load the server's profiles: type the profile name.</Help>}
              </Field>
              <Field>
                <label className={LABEL} htmlFor="defaultPipeline">Default pipeline (optional)</label>
                <Input
                  id="defaultPipeline"
                  value={shownPipeline}
                  disabled={!originChanged && !live('defaultPipeline')}
                  placeholder="Server default"
                  {...invalid('defaultPipeline')}
                  onChange={(e) => {
                    if (originChanged) setNewPipeline(e.target.value);
                    else setPipeline(e.target.value);
                    edited('defaultPipeline');
                  }}
                />
                {fieldError('defaultPipeline')}
                {!originChanged && unreadable('defaultPipeline', LABELS.defaultPipeline)}
                <Help>{originChanged ? ORIGIN_HELP('pipeline') : "Leave blank to use the server's default."}</Help>
              </Field>
              <Field>
                <label className={LABEL} htmlFor="domainAllow">Only capture on these domains</label>
                <Textarea
                  id="domainAllow"
                  rows={3}
                  value={allow}
                  disabled={!live('domainAllow')}
                  {...invalid('domainAllow')}
                  onChange={(e) => {
                    setAllow(e.target.value);
                    edited('domainAllow');
                  }}
                />
                {fieldError('domainAllow')}
                {unreadable('domainAllow', LABELS.domainAllow)}
                <Help>
                  One per line: example.com for that site only, *.example.com for its subdomains only (not
                  example.com itself). Leave empty to allow every domain.
                </Help>
              </Field>
              <Field>
                <label className={LABEL} htmlFor="domainDeny">Never capture on these domains</label>
                <Textarea
                  id="domainDeny"
                  rows={3}
                  value={deny}
                  disabled={!live('domainDeny')}
                  {...invalid('domainDeny')}
                  onChange={(e) => {
                    setDeny(e.target.value);
                    edited('domainDeny');
                  }}
                />
                {fieldError('domainDeny')}
                {unreadable('domainDeny', LABELS.domainDeny)}
                <Help>
                  Same form, but *.example.com also blocks example.com itself. A domain on both lists is never
                  captured. Checked before anything about the page is sent.
                </Help>
              </Field>
              <Separator />
              <Field>
                <span id="defaultHighlightStance" className={LABEL}>{LABELS.defaultHighlightStance}</span>
                <StancePicker
                  value={highlightStance}
                  onChange={setHighlightStance}
                  labelledBy="defaultHighlightStance"
                  disabled={!live('defaultHighlightStance')}
                />
                {unreadable('defaultHighlightStance', LABELS.defaultHighlightStance)}
                <Help>Each new highlight starts with this stance. Pick the selected one again for none.</Help>
              </Field>
              <Field>
                <span id="defaultStance" className={LABEL}>{LABELS.defaultStance}</span>
                <StancePicker
                  value={otherStance}
                  onChange={setOtherStance}
                  labelledBy="defaultStance"
                  disabled={!live('defaultStance')}
                />
                {unreadable('defaultStance', LABELS.defaultStance)}
                <Help>Page, element and note captures start with this stance. Pick the selected one again for none.</Help>
              </Field>
              <Field>
                <span className={LABEL}>{LABELS.stanceStyle}</span>
                <RatingStyles>
                  <RatingAppearancePicker
                    pref={stylePref}
                    items={STANCE_ITEMS}
                    label={LABELS.stanceStyle}
                    labels={STANCE_STYLE_LABEL}
                    classes={STYLE_PICKER_CLASSES}
                  />
                </RatingStyles>
                <Help>How every stance picker draws the five stances: on pages, in the side panel and here.</Help>
              </Field>
              <Separator />
              <Field>
                <span id="openIn" className={LABEL}>{LABELS.openIn}</span>
                {/* One exclusive choice, written as the stance filter writes its own: one tab stop, arrows between. */}
                <ToggleGroup
                  type="single"
                  variant="outline"
                  size="sm"
                  spacing={1}
                  role="radiogroup"
                  aria-labelledby="openIn"
                  aria-describedby="openIn-help"
                  value={openIn ?? ''}
                  disabled={!live('openIn')}
                  // Clicking the chosen one again keeps it: one is always chosen.
                  onValueChange={(v) => v && setOpenIn(v as OpenIn)}
                  className="flex-wrap"
                >
                  {(Object.keys(OPEN_IN_LABELS) as OpenIn[]).map((v) => (
                    <ToggleGroupItem key={v} value={v} className={STANCE_PICKED_ITEM}>
                      {OPEN_IN_LABELS[v]}
                    </ToggleGroupItem>
                  ))}
                </ToggleGroup>
                {unreadable('openIn', LABELS.openIn)}
                <Help id="openIn-help">
                  Where the toolbar button, shortcuts, menus and the address bar open ctxt. If the side panel stays empty
                  in Brave, choose Window.
                </Help>
              </Field>
              <Separator />
              <Field>
                <Check>
                  <Checkbox
                    id="lookupsEnabled"
                    checked={local && lookups}
                    disabled={!local || !live('lookupsEnabled')}
                    onCheckedChange={(v) => void toggleLookups(v === true)}
                  />
                  <label className={LABEL} htmlFor="lookupsEnabled">Look up the page you are on</label>
                </Check>
                {unreadable('lookupsEnabled', LABELS.lookupsEnabled)}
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
                  <Checkbox
                    id="redactEnabled"
                    checked={redact !== 'off'}
                    disabled={!live('redactPreset')}
                    onCheckedChange={(v) => setRedact(v === true ? 'default' : 'off')}
                  />
                  <label className={LABEL} htmlFor="redactEnabled">Redact secret-shaped text before sending (best effort)</label>
                </Check>
                {unreadable('redactPreset', LABELS.redactPreset)}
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
                  disabled={!live('redactCustom')}
                  {...invalid('redactCustom')}
                  onChange={(e) => {
                    setRedactCustom(e.target.value);
                    edited('redactCustom');
                  }}
                />
                {fieldError('redactCustom')}
                {unreadable('redactCustom', LABELS.redactCustom)}
                <Help>
                  One entry per line. Each line is matched as exact text, letter for letter. Applied only while
                  redaction is on; never sent to the server.
                </Help>
              </Field>
            </CardContent>
            <CardFooter className="flex-col items-stretch gap-2">
              <Button type="submit" className="self-start" aria-describedby="save-result">
                Save
              </Button>
              {result('save-result', saveMessage)}
            </CardFooter>
          </Card>
        </form>
      </div>
    </StanceStyleProvider>
  );
}
