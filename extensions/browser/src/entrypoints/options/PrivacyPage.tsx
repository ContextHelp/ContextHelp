import { ChevronDown, ChevronUp } from 'lucide-react';
import { RadioGroup as RadioGroupPrimitive } from 'radix-ui';
import { useEffect, useMemo, useRef, useState } from 'react';
import { ensureTabsAccess, revokeTabsAccess } from '../../access';
import { checkSettingsPatch, isLocalhost, parseList, type SettingsFieldsPatch } from '../../models/settings';
import { REDACT_PRESETS, type RedactPreset } from '../../redact/presets';
import { lookupService, type LookupStatus } from '../../services/contracts';
import { settingsService } from '../../services/settings';
import { ChipInput } from '../../ui/composites/ChipInput';
import { Field, FieldHelp, FieldLabel } from '../../ui/composites/Field';
import { SwitchRow } from '../../ui/composites/SwitchRow';
import { cn } from '../../ui/lib/cn';
import { Alert } from '../../ui/primitives/alert';
import { Button } from '../../ui/primitives/button';
import { Textarea } from '../../ui/primitives/textarea';
import type { SettingsView } from '../../worker/settings';
import { SettingsPage } from './SettingsPage';
import { LABELS, reasonText, sentence, useFieldState, valueOf, type FieldKey, type FieldName, type Message } from './shared';

const PRESET_LABEL: Record<RedactPreset, string> = { default: 'Default', strict: 'Strict', minimal: 'Minimal', off: 'Off' };

/** What each preset removes, under the choice. */
const PRESET_HELP: Record<RedactPreset, string> = {
  default: 'Default removes secrets only (best effort).',
  strict: 'Strict also removes emails, phone numbers and IP addresses (best effort).',
  minimal: 'Minimal removes keys and tokens only (best effort).',
  off: 'Off sends text as it is, the exact text below included.',
};

/** What every preset but Off covers, and what it does not: behind "What it covers". */
const PRESET_SCOPE =
  'Secrets are text shaped like API keys and tokens, passwords, card numbers and US social security numbers. Covers the title, note, hints, mentions and captured text this extension sends; Strict also clears personal data from the selectors of picked elements. Page addresses are sent as they are, and pages the server fetches itself are not covered.';

/** The tabs grant was refused when lookups were turned on. */
const TABS_DENIED = 'Lookups stay off: the browser did not allow reading the address of your tabs.';

/** The saved server did not confirm it skips search history for lookups. */
const HISTORY_RECORDED =
  'Lookups are off for this server: it does not confirm that it skips search history for them. Update the server.';

const ORDER: readonly FieldKey[] = ['domainAllow', 'domainDeny', 'redactCustom'];

interface Draft {
  lookups: boolean;
  preset: RedactPreset;
  custom: string;
  allow: string[];
  deny: string[];
  review: boolean;
}

const draftOf = (view: SettingsView): Draft => ({
  lookups: valueOf(view, 'lookupsEnabled', false),
  preset: valueOf(view, 'redactPreset', 'default'),
  custom: valueOf(view, 'redactCustom', []).join('\n'),
  allow: valueOf(view, 'domainAllow', []),
  deny: valueOf(view, 'domainDeny', []),
  review: valueOf(view, 'reviewQueued', true),
});

const same = (a: Draft, b: Draft) => JSON.stringify(a) === JSON.stringify(b);

/**
 * What leaves this browser: page lookups, redaction before sending (a
 * preset plus exact text), the domains captures may come from, and whether
 * captures queued for one server wait for review after the server changes.
 */
export function PrivacyPage({ view, onSaved, onBack }: { view: SettingsView; onSaved: (v: SettingsView) => void; onBack: () => void }) {
  const settings = settingsService.get();
  const lookup = useMemo(() => lookupService.get(), []);
  const serverOk = view.serverUrl.status === 'ok';
  // Lookups read as failed while the server does; the server's message covers both.
  const fields: FieldName[] = ['redactPreset', 'redactCustom', 'domainAllow', 'domainDeny', 'reviewQueued', ...(serverOk ? (['lookupsEnabled'] as const) : [])];
  const f = useFieldState(view, fields, ORDER);
  const loaded = draftOf(view);
  const [draft, setDraft] = useState<Draft>(loaded);
  const [message, setMessage] = useState<Message>(null);
  const [tabsDenied, setTabsDenied] = useState(false);
  const [lookupStatus, setLookupStatus] = useState<LookupStatus | null>(null);
  const [covers, setCovers] = useState(false);
  const set = (patch: Partial<Draft>) => setDraft((d) => ({ ...d, ...patch }));
  const local = view.serverUrl.status === 'ok' && isLocalhost(view.serverUrl.value);
  const dirty = !same(draft, loaded) || f.anyEntered;

  // The tabs grant asked for by turning lookups on, until lookups are saved
  // on: Cancel, Back or closing settings gives it back.
  const unsavedGrant = useRef(false);
  const giveGrantBack = () => {
    if (!unsavedGrant.current) return;
    unsavedGrant.current = false;
    revokeTabsAccess().catch(() => undefined);
  };

  useEffect(() => {
    // Only to say why lookups are off; nothing shown when it cannot be read.
    lookup.status().then(setLookupStatus, () => setLookupStatus(null));
  }, [lookup]);

  useEffect(() => giveGrantBack, []);

  function cancel() {
    giveGrantBack();
    setDraft(loaded);
    setTabsDenied(false);
    setMessage(null);
    f.clear();
  }

  // Turning lookups on asks for the tabs grant first thing in the click,
  // while the browser still counts it as the user's gesture.
  async function toggleLookups(on: boolean) {
    if (!on) {
      set({ lookups: false });
      setTabsDenied(false);
      return;
    }
    const granted = await ensureTabsAccess();
    if (granted && !loaded.lookups) unsavedGrant.current = true;
    set({ lookups: granted });
    setTabsDenied(!granted);
  }

  async function save() {
    const patch: SettingsFieldsPatch = {
      ...(f.live('domainAllow') ? { domainAllow: draft.allow } : {}),
      ...(f.live('domainDeny') ? { domainDeny: draft.deny } : {}),
      // Only when changed here (the switch moves only for a local server): a
      // choice kept while the server is not local survives other edits.
      ...(serverOk && f.live('lookupsEnabled') && draft.lookups !== loaded.lookups ? { lookupsEnabled: draft.lookups } : {}),
      ...(f.live('redactPreset') ? { redactPreset: draft.preset } : {}),
      ...(f.live('redactCustom') ? { redactCustom: parseList(draft.custom) } : {}),
      ...(f.live('reviewQueued') ? { reviewQueued: draft.review } : {}),
    };
    const checked = checkSettingsPatch(patch);
    if (!checked.ok) {
      setMessage(null);
      f.markInvalid({ [checked.field]: reasonText(checked.reason) }, { save: true });
      return;
    }
    try {
      const res = await settings.update(checked.patch);
      // Lookups not on in effect (off, unreadable, or the server not local)
      // need no tabs grant; the worker forgets every lookup answer when it goes.
      const saved = res.settings;
      const on = saved.serverUrl.status === 'ok' && isLocalhost(saved.serverUrl.value) && valueOf(saved, 'lookupsEnabled', false);
      unsavedGrant.current = false;
      if (!on) revokeTabsAccess().catch(() => undefined);
      setDraft(draftOf(res.settings));
      f.clear();
      setMessage({ kind: 'ok', text: 'Saved.' });
      onSaved(res.settings);
    } catch (err) {
      setMessage({ kind: 'error', text: `Not saved: ${sentence(err)}` });
    }
  }

  return (
    <SettingsPage title="Privacy" onBack={onBack} onSubmit={save} dirty={dirty} bodyClassName="gap-4"
      saveBar={{ invalid: f.errorCount, message, onCancel: cancel }}>
      <div className="flex min-w-0 flex-col gap-1.5">
        <SwitchRow
          id="lookupsEnabled"
          title={LABELS.lookupsEnabled}
          help={
            local
              ? 'Off by default. When on, each page address is sent to your server.'
              : 'Available only with a server on this computer (localhost): lookups send the address of each page you visit.'
          }
          checked={local && draft.lookups}
          disabled={!local || !f.live('lookupsEnabled')}
          onCheckedChange={(on) => void toggleLookups(on)}
        />
        {f.unreadable('lookupsEnabled', LABELS.lookupsEnabled)}
        {local && lookupStatus === 'history-recorded' && <FieldHelp>{HISTORY_RECORDED}</FieldHelp>}
        {tabsDenied && <Alert variant="destructive">{TABS_DENIED}</Alert>}
      </div>
      <Field>
        <FieldLabel id="redactPreset-label">{LABELS.redactPreset}</FieldLabel>
        <RadioGroupPrimitive.Root
          aria-labelledby="redactPreset-label"
          aria-describedby="redactPreset-help"
          value={draft.preset}
          disabled={!f.live('redactPreset')}
          orientation="horizontal"
          onValueChange={(v) => set({ preset: v as RedactPreset })}
          className="flex min-w-0 gap-0.5 rounded-lg bg-muted p-[3px]"
        >
          {REDACT_PRESETS.map((p, i) => (
            <RadioGroupPrimitive.Item
              key={p}
              // "Enter a new value" focuses the first preset.
              id={i === 0 ? 'redactPreset' : undefined}
              value={p}
              className={cn(
                'min-w-0 grow basis-0 rounded-md py-[7px] text-label text-muted-foreground outline-none',
                'hover:text-foreground focus-visible:focus-ring disabled:cursor-not-allowed disabled:text-disabled-foreground',
                'data-[state=checked]:bg-secondary data-[state=checked]:font-semibold data-[state=checked]:text-foreground data-[state=checked]:ring-1 data-[state=checked]:ring-muted-foreground',
              )}
            >
              {PRESET_LABEL[p]}
            </RadioGroupPrimitive.Item>
          ))}
        </RadioGroupPrimitive.Root>
        {f.unreadable('redactPreset', LABELS.redactPreset)}
        <FieldHelp id="redactPreset-help">{PRESET_HELP[draft.preset]}</FieldHelp>
        {/* Off covers nothing, so there is nothing to show. */}
        {draft.preset !== 'off' && (
          <div className="flex min-w-0 flex-col gap-2">
            <Button
              type="button"
              variant="link"
              size="sm"
              aria-expanded={covers}
              aria-controls={covers ? 'redactPreset-scope' : undefined}
              className="h-6 gap-1 self-start px-0 text-small has-[>svg]:px-0"
              onClick={() => setCovers((c) => !c)}
            >
              What it covers
              {covers ? (
                <ChevronUp aria-hidden strokeWidth={2.2} className="size-3.5" />
              ) : (
                <ChevronDown aria-hidden strokeWidth={2.2} className="size-3.5" />
              )}
            </Button>
            {covers && (
              <p id="redactPreset-scope" className="rounded-md bg-info-bg px-2.5 py-[9px] text-label leading-[17px] text-foreground">
                {PRESET_SCOPE}
              </p>
            )}
          </div>
        )}
      </Field>
      <Field>
        <FieldLabel htmlFor="redactCustom">{LABELS.redactCustom}</FieldLabel>
        <Textarea
          id="redactCustom"
          rows={3}
          value={draft.custom}
          disabled={!f.live('redactCustom')}
          {...f.invalid('redactCustom', 'redactCustom-help')}
          onChange={(e) => {
            set({ custom: e.target.value });
            f.edited('redactCustom');
          }}
        />
        {f.fieldError('redactCustom')}
        {f.unreadable('redactCustom', LABELS.redactCustom)}
        <FieldHelp id="redactCustom-help">
          One entry per line. Each line is matched as exact text, letter for letter. Applied with every preset but Off;
          never sent to the server.
        </FieldHelp>
      </Field>
      <Field>
        <FieldLabel htmlFor="domainAllow">{LABELS.domainAllow}</FieldLabel>
        <ChipInput
          id="domainAllow"
          label={LABELS.domainAllow}
          values={draft.allow}
          placeholder="add a domain"
          disabled={!f.live('domainAllow')}
          {...f.invalid('domainAllow', 'domainAllow-help')}
          onChange={(allow) => {
            set({ allow });
            f.edited('domainAllow');
          }}
        />
        {f.fieldError('domainAllow')}
        {f.unreadable('domainAllow', LABELS.domainAllow)}
        <FieldHelp id="domainAllow-help">
          example.com for that site only, *.example.com for its subdomains only (not example.com itself). Leave empty
          to allow every domain.
        </FieldHelp>
      </Field>
      <Field>
        <FieldLabel htmlFor="domainDeny">{LABELS.domainDeny}</FieldLabel>
        <ChipInput
          id="domainDeny"
          label={LABELS.domainDeny}
          values={draft.deny}
          placeholder="add a domain"
          disabled={!f.live('domainDeny')}
          {...f.invalid('domainDeny', 'domainDeny-help')}
          onChange={(deny) => {
            set({ deny });
            f.edited('domainDeny');
          }}
        />
        {f.fieldError('domainDeny')}
        {f.unreadable('domainDeny', LABELS.domainDeny)}
        <FieldHelp id="domainDeny-help">
          Same form, but *.example.com also blocks example.com itself. A domain on both lists is never captured.
          Checked before anything about the page is sent.
        </FieldHelp>
      </Field>
      <div className="flex min-w-0 flex-col gap-1.5">
        <SwitchRow
          id="reviewQueued"
          title={LABELS.reviewQueued}
          help={
            draft.review
              ? 'On: queued captures wait in Recent until you confirm them.'
              : 'Off: queued captures are sent to the new server automatically; captures held before you turn this off still wait in Recent.'
          }
          checked={draft.review}
          disabled={!f.live('reviewQueued')}
          onCheckedChange={(review) => set({ review })}
        />
        {f.unreadable('reviewQueued', LABELS.reviewQueued)}
      </div>
    </SettingsPage>
  );
}
