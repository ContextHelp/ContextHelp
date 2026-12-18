import { useEffect, useMemo, useRef, useState, type ReactNode } from 'react';
import { RatingAppearancePicker } from '@exo/adapter-react/rating';
import type { AppearancePreference } from '@exo/rating';
import type { PipelineSummary, Profile } from '../../api/types';
import type { Stance } from '../../models/captures';
import { checkSettingsPatch, type SettingsFieldsPatch } from '../../models/settings';
import { apiService } from '../../services/api';
import { settingsService } from '../../services/settings';
import { Field, FieldHelp, FieldLabel } from '../../ui/composites/Field';
import { Select, type SelectOption } from '../../ui/composites/Select';
import { STANCE_ITEMS, StancePicker, StanceStyleProvider, ensureRatingStyles } from '../../ui/composites/StancePicker';
import { cn } from '../../ui/lib/cn';
import { Input } from '../../ui/primitives/input';
import { STANCE_STYLES, STANCE_STYLE_DEFAULT, STANCE_STYLE_LABEL, isStanceStyle, type StanceStyle } from '../../ui/stance';
import type { SettingsView } from '../../worker/settings';
import { SettingsPage } from './SettingsPage';
import { LABELS, reasonText, sentence, useFieldState, valueOf, type FieldKey, type Message } from './shared';

const FIELDS = ['defaultProfile', 'defaultPipeline', 'defaultHighlightStance', 'defaultStance'] as const;
const ORDER: readonly FieldKey[] = ['defaultProfile', 'defaultPipeline'];

/**
 * The Stance style field's choice, in the shape the shared appearance
 * picker edits: the page's own value, sent with Save like every field here.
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
      /** The page's value changed (Cancel, or a save): the picker follows. */
      show(next: string) {
        if (next === current) return;
        current = next;
        for (const fn of [...listeners]) fn(next);
      },
    };
    // One preference for the page's life; `show` carries later values.
  }, []);
  useEffect(() => pref.show(value), [pref, value]);
  return pref;
}

/**
 * The style choices wrap in a narrow panel: tiles wrap, and each tile's
 * preview row wraps inside it (the tile centres the row at its natural
 * width otherwise). Preview icons are 16px: the picker's tile rule sets
 * every item under it, the preview's cells included, to height auto, so
 * an icon sized as a share of its cell draws as a dot.
 */
const STYLE_PICKER_CLASSES = {
  root: 'flex-wrap',
  item: cn(
    'max-w-full [&_[data-slot=rating-preview]]:max-w-full [&_[data-slot=rating-preview]]:flex-wrap [&_[data-slot=rating-preview]]:justify-center',
    '[&_[data-slot=rating-preview]_svg]:size-4',
  ),
};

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

/** The choices for a server list: none first, then the list, with the saved value kept if the list lacks it. */
function choices(none: string, names: readonly string[], saved: string): SelectOption[] {
  const list = saved && !names.includes(saved) ? [...names, saved] : names;
  return [{ value: '', label: none }, ...list.map((n) => ({ value: n, label: n }))];
}

interface Draft {
  profile: string;
  pipeline: string;
  highlight: Stance | null;
  other: Stance | null;
  style: StanceStyle;
}

const draftOf = (view: SettingsView): Draft => ({
  profile: valueOf(view, 'defaultProfile', ''),
  pipeline: valueOf(view, 'defaultPipeline', ''),
  highlight: valueOf(view, 'defaultHighlightStance', null),
  other: valueOf(view, 'defaultStance', null),
  style: view.stanceStyle,
});

const same = (a: Draft, b: Draft) =>
  a.profile === b.profile && a.pipeline === b.pipeline && a.highlight === b.highlight && a.other === b.other && a.style === b.style;

/**
 * What a new capture starts with: the server profile and pipeline it is
 * sent to, the default stances, and how stance pickers draw. The profile
 * and pipeline lists come from the server; when a list cannot be loaded
 * the field takes a typed name.
 */
export function DefaultsPage({ view, onSaved, onBack }: { view: SettingsView; onSaved: (v: SettingsView) => void; onBack: () => void }) {
  const settings = settingsService.get();
  const api = useMemo(() => apiService.get(), []);
  const f = useFieldState(view, FIELDS, ORDER);
  const loaded = draftOf(view);
  const [draft, setDraft] = useState<Draft>(loaded);
  const [message, setMessage] = useState<Message>(null);
  const [profiles, setProfiles] = useState<Profile[] | 'failed' | null>(null);
  const [pipelines, setPipelines] = useState<PipelineSummary[] | 'failed' | null>(null);
  const set = (patch: Partial<Draft>) => setDraft((d) => ({ ...d, ...patch }));
  const stylePref = useFormStanceStyle(draft.style, (style) => set({ style }));

  useEffect(() => {
    api.profiles().then(setProfiles, () => setProfiles('failed'));
    api.pipelines().then(setPipelines, () => setPipelines('failed'));
  }, [api]);

  const dirty = !same(draft, loaded) || f.anyEntered;
  // The server marks its default profile; with none marked, it has no default.
  const profileNone = Array.isArray(profiles) && !profiles.some((p) => p.default) ? 'No default' : 'Server default';

  function cancel() {
    setDraft(loaded);
    setMessage(null);
    f.clear();
  }

  async function save() {
    const fields: SettingsFieldsPatch = {
      ...(f.live('defaultProfile') ? { defaultProfile: draft.profile } : {}),
      ...(f.live('defaultPipeline') ? { defaultPipeline: draft.pipeline } : {}),
      ...(f.live('defaultHighlightStance') ? { defaultHighlightStance: draft.highlight } : {}),
      ...(f.live('defaultStance') ? { defaultStance: draft.other } : {}),
      stanceStyle: draft.style,
    };
    const checked = checkSettingsPatch(fields);
    if (!checked.ok) {
      setMessage(null);
      f.markInvalid({ [checked.field]: reasonText(checked.reason) }, { save: true });
      return;
    }
    try {
      const res = await settings.update(checked.patch);
      setDraft(draftOf(res.settings));
      f.clear();
      setMessage({ kind: 'ok', text: 'Saved.' });
      onSaved(res.settings);
    } catch (err) {
      setMessage({ kind: 'error', text: `Not saved: ${sentence(err)}` });
    }
  }

  /** A server list as a picker, or a text field when the list cannot be loaded. */
  function serverChoice(field: 'defaultProfile' | 'defaultPipeline', value: string, names: string[] | 'failed' | null, none: string) {
    const onValue = (v: string) => {
      set(field === 'defaultProfile' ? { profile: v } : { pipeline: v });
      f.edited(field);
    };
    if (names === 'failed') {
      return (
        <Input
          id={field}
          value={value}
          placeholder="Server default"
          disabled={!f.live(field)}
          {...f.invalid(field)}
          onChange={(e) => onValue(e.target.value)}
        />
      );
    }
    return (
      <Select
        id={field}
        value={value}
        options={choices(none, names ?? [], value)}
        disabled={!f.live(field)}
        aria-busy={names === null}
        {...f.invalid(field)}
        onValueChange={onValue}
      />
    );
  }

  return (
    // The stance defaults below draw in the style picked here, saved or not.
    <StanceStyleProvider value={draft.style}>
      <SettingsPage
        title="Defaults"
        onBack={onBack}
        onSubmit={save}
        dirty={dirty}
      saveBar={{ invalid: f.errorCount, message, onCancel: cancel }}
      >
        <Field>
          <FieldLabel htmlFor="defaultProfile">Profile</FieldLabel>
          {serverChoice(
            'defaultProfile',
            draft.profile,
            Array.isArray(profiles) ? profiles.map((p) => p.slug) : profiles,
            profileNone,
          )}
          {f.fieldError('defaultProfile')}
          {f.unreadable('defaultProfile', LABELS.defaultProfile)}
          {profiles === 'failed' && <FieldHelp>Could not load the server's profiles: type the profile name.</FieldHelp>}
        </Field>
        <Field>
          <FieldLabel htmlFor="defaultPipeline">Pipeline</FieldLabel>
          {serverChoice(
            'defaultPipeline',
            draft.pipeline,
            Array.isArray(pipelines) ? pipelines.map((p) => p.name) : pipelines,
            'Server default',
          )}
          {f.fieldError('defaultPipeline')}
          {f.unreadable('defaultPipeline', LABELS.defaultPipeline)}
          {pipelines === 'failed' && (
            <FieldHelp>Could not load the server's pipelines (the API token may not list them): type the pipeline name.</FieldHelp>
          )}
        </Field>
        <Field>
          <FieldLabel id="defaultHighlightStance">{LABELS.defaultHighlightStance}</FieldLabel>
          <StancePicker
            size="compact"
            keysHint={false}
            value={draft.highlight}
            onChange={(highlight) => set({ highlight })}
            labelledBy="defaultHighlightStance"
            disabled={!f.live('defaultHighlightStance')}
          />
          {f.unreadable('defaultHighlightStance', LABELS.defaultHighlightStance)}
          <FieldHelp>Pick the selected one again for none. Page and element captures have their own default.</FieldHelp>
        </Field>
        <Field>
          <FieldLabel id="defaultStance">{LABELS.defaultStance}</FieldLabel>
          <StancePicker
            size="compact"
            keysHint={false}
            value={draft.other}
            onChange={(other) => set({ other })}
            labelledBy="defaultStance"
            disabled={!f.live('defaultStance')}
          />
          {f.unreadable('defaultStance', LABELS.defaultStance)}
          <FieldHelp>Page and element captures start with this stance. Pick the selected one again for none.</FieldHelp>
        </Field>
        <Field>
          <FieldLabel>{LABELS.stanceStyle}</FieldLabel>
          <RatingStyles>
            <RatingAppearancePicker
              pref={stylePref}
              items={STANCE_ITEMS}
              label={LABELS.stanceStyle}
              labels={STANCE_STYLE_LABEL}
              classes={STYLE_PICKER_CLASSES}
            />
          </RatingStyles>
          <FieldHelp>How every stance picker draws the five stances: on pages, in the side panel and here.</FieldHelp>
        </Field>
      </SettingsPage>
    </StanceStyleProvider>
  );
}
