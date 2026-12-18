import { useCallback, useEffect, useId, useRef, useState, type ReactNode } from 'react';
import { describeError } from '../../../api/errors';
import { useFormDraft, type FormDraftStore, type StagedElement } from '../../../assist/related-draft';
import { useRelated } from '../../../assist/related-hooks';
import { RelatedSection } from '../../../assist/RelatedList';
import { parseHint } from '../../../hint';
import { useNavigate } from '../../../routes/router';
import { useIsOwner } from '../../../data/capture-hooks';
import { useActiveProfile, useCaptures, useThisPage } from '../../../data/hooks';
import type { CaptureSummary } from '../../../data/source';
import type { Stance } from '../../../models/captures';
import type { Page } from '../../../page';
import type { CaptureService, ExtractKind } from '../../../services/contracts';
import { normalizeUrl } from '../../../url/normalize';
import type { FormPreview } from '../../../services/preview';
import { UNAVAILABLE_TEXT } from '../../../models/settings';
import type { SettingsView } from '../../../worker/settings';
import { StancePicker } from '../../../ui/composites/StancePicker';
import { Alert, AlertDescription } from '../../../ui/primitives/alert';
import { Button } from '../../../ui/primitives/button';
import { Card, CardContent, CardHeader, CardTitle } from '../../../ui/primitives/card';
import { FooterAction } from '../footer-action';
import { Skeleton } from '../../../ui/primitives/skeleton';
import { Tabs, TabsContent, TabsList, TabsTrigger } from '../../../ui/primitives/tabs';
import { relativeTime } from '../../../ui/relative-time';
import { usePrefixCompletions, useCreatedValues } from '../../../assist/Autocomplete';
import { MATCH_ONLY_HOSTED, SuggestedChips, useSuggestedChips } from '../../../assist/SuggestedChips';
import type { Backends, SuggestService } from '../../../assist/suggest';
import { Autocomplete } from '../../../ui/composites/Autocomplete';
import { TagChips } from '../../../ui/composites/TagChips';
import { useOpenOptions } from '../open-options';
import { useActivePage } from './active-page';
import { CapturedBefore } from './CapturedBefore';
import { LookupsOff } from './LookupsOff';
import { primaryLabel, viewOfPage } from './primary';
import { SelectionPreview, selectionSendable, useSelectionPeek } from './SelectionPreview';
import { Field, Help, LABEL } from './field';
import { HintField } from './HintField';
import { NothingToSend, Refused, send, type Senders } from './send';

/** What the form calls: the worker's services and the browser's active tab. */
export interface FormServices extends Senders {
  /** As `Senders`, plus the Element tab's pick and the Selection tab's read (nothing staged or sent). */
  capture: Senders['capture'] & Pick<CaptureService, 'pick' | 'selection'>;
  /**
   * Asks for `scripting` and host access for the site of `url` in one
   * prompt (resolves true at once when both are held). Called first thing
   * in the click handler, before any await: Firefox drops the user action
   * after one, and the worker never prompts.
   */
  clipAccess: { request(url: string): Promise<boolean> };
  /**
   * Turn page lookups on from the Page tab: asks for the tabs grant first
   * thing in the click, then saves the setting. False when refused.
   */
  lookups: { turnOn(): Promise<boolean> };
  /** Suggested chips and `#`/`@` completion, asked through the worker. */
  suggest: Pick<SuggestService, 'draft' | 'prefix'>;
  activePage(): Promise<Page>;
  /** Calls back when the active tab changes; returns the unsubscribe. */
  watchActivePage(onChange: () => void): () => void;
  /** The ingest preview on the tab the form would capture. */
  preview: FormPreview;
  /** The worker's settings view: the stance defaults, only where it could read them. */
  settings: { get(): Promise<Pick<SettingsView, 'defaultStance' | 'defaultHighlightStance'>> };
  /** Calls back after any settings write (`settings:changed`); returns the unsubscribe. */
  watchSettings(onChange: () => void): () => void;
}

type StanceDefaults = { page: Stance | null; highlight: Stance | null };

/** The stance defaults from the worker, read on mount and after every settings write; none until read. */
function useStanceDefaults(s: Pick<FormServices, 'settings' | 'watchSettings'>): StanceDefaults {
  const [defaults, setDefaults] = useState<StanceDefaults>({ page: null, highlight: null });
  useEffect(() => {
    let live = true;
    const read = () =>
      void s.settings.get().then(
        (view) => {
          if (!live) return;
          // A default the worker could not read prefills nothing.
          setDefaults({
            page: view.defaultStance.status === 'ok' ? view.defaultStance.value : null,
            highlight: view.defaultHighlightStance.status === 'ok' ? view.defaultHighlightStance.value : null,
          });
        },
        () => undefined,
      );
    read();
    const off = s.watchSettings(read);
    return () => {
      live = false;
      off();
    };
  }, [s]);
  return defaults;
}

/** The note hint for the owner's credential: no one else reads the note. */
export const OWNER_NOTE_HINT = 'notes are private to you';
/**
 * The note hint for any other credential, and while the caller is unknown:
 * true for every caller, since the owner reads notes a restricted principal
 * writes, the people the owner shares with do not, and the writer does not
 * get the note back.
 */
export const RESTRICTED_NOTE_HINT =
  "the server owner can read your notes; people they share with cannot. you won't see it again";

/** The refusal for a page that is not http(s). */
const PAGE_REFUSED = 'Only http and https pages can be captured.';

/** Kind tabs, in order. */
const KINDS: ReadonlyArray<{ kind: ExtractKind; tab: string }> = [
  { kind: 'page', tab: 'Page' },
  { kind: 'selection', tab: 'Selection' },
  { kind: 'element', tab: 'Element' },
];

const DONE = 'Captured.';

/**
 * How long ago Recent on this device last sent a capture of the page at
 * `captureUrl` (a normalized URL), or null when it holds none. `captures`
 * are newest first.
 */
export function capturedHere(captures: readonly CaptureSummary[] | undefined, captureUrl: string | undefined, now = Date.now()): string | null {
  if (!captures || !captureUrl) return null;
  const hit = captures.find((c) => (c.state === 'sent' || c.state === 'done') && normalizeUrl(c.url) === captureUrl);
  return hit ? relativeTime(hit.createdAt, now) || null : null;
}

/** The page's address as the form shows it: host and path, no scheme. */
export function shortUrl(url: string): string {
  try {
    const u = new URL(url);
    if (u.protocol !== 'http:' && u.protocol !== 'https:') return url;
    const path = u.pathname === '/' ? '' : u.pathname;
    return `${u.host}${path}${u.search}`;
  } catch {
    return url;
  }
}

type Status = { kind: 'idle' } | { kind: 'sending' } | { kind: 'done'; text: string } | { kind: 'error'; text: string };

/** `text` with `token` appended as its own hint, unless it already holds it (case-insensitive). */
function withToken(text: string, token: string): string {
  const has = text.split(/[\s,]+/).some((t) => t.toLowerCase() === token.toLowerCase());
  if (has) return text;
  const head = text.trimEnd();
  return head ? `${head} ${token}` : token;
}

/** Under a picked element while the shown page is not the one it was picked on: it is not sent there. */
export const PICKED_ELSEWHERE = 'Picked on another page. Go back to it to clip, or pick again here.';

/** Whether `element` was picked on `page`: the same tab, at the same URL. */
const pickedOn = (element: StagedElement, page: Page | null): boolean =>
  !!page?.captureUrl && element.tabId === page.tabId && normalizeUrl(element.url) === page.captureUrl;

/** The element picker was cancelled; matched by name, as it crosses messaging as plain data. */
const isPickCancelled = (e: unknown): boolean => (e as { name?: unknown } | null)?.name === 'PickerCancelled';

function messageOf(e: unknown): string {
  if (e instanceof Refused) return e.message;
  if (e instanceof NothingToSend) return 'Nothing to send.';
  return describeError(e);
}

/**
 * Hold the ingest preview on `tabId` while it is set: the worker shows it
 * on the page and takes it off once the form lets go, or the panel
 * closes. A new document in the same tab (`url`) is held again.
 */
function useIngestPreview(preview: FormPreview, tabId: number | undefined, url: string | undefined) {
  useEffect(() => {
    if (tabId === undefined) return;
    preview.hold(tabId);
    return () => preview.release(tabId);
  }, [preview, tabId, url]);
}

/** The tab the form acts on: title, address (or "(no URL)") and why it cannot be captured. */
function PageSummary({ page }: { page: Page | null }) {
  if (page === null) return <Skeleton role="status" aria-label="Loading" className="h-10 w-full" />;
  return (
    <section aria-label="Current page" className="flex flex-col gap-0.5">
      <p className="text-title font-semibold break-words text-foreground">{page.title || '(untitled)'}</p>
      <p className="font-mono text-label break-all text-muted-foreground">{page.url ? shortUrl(page.url) : '(no URL)'}</p>
      {!page.captureUrl && (
        <div className="mt-2">
          <Refusal text={PAGE_REFUSED} />
        </div>
      )}
    </section>
  );
}

/** Said once lookups were turned on from the banner. */
export const LOOKUPS_ON = 'Lookups are on.';

/**
 * The Page tab's banner: what the server holds for the page, or why
 * nothing was looked up when lookups are off. Nothing for any other
 * reason, nor before the page's read answers. Once lookups are turned on
 * here, the lookups-off banner (and the button that had focus) goes: focus
 * moves to what replaces it and a status says lookups are on.
 */
function PageBanner({
  services,
  page,
  fallback,
}: {
  services: FormServices;
  page: Page | null;
  /** Focused when lookups were turned on and no banner replaces the lookups-off one. */
  fallback: React.RefObject<HTMLElement | null>;
}) {
  // An answer for another tab (read before a switch, or kept after a failed read) is not shown.
  const view = viewOfPage(useThisPage().data, page?.captureUrl);
  const captures = useCaptures().data;
  const openSettings = useOpenOptions() ?? undefined;
  const [said, setSaid] = useState('');
  const refocus = useRef(false);
  const box = useRef<HTMLDivElement>(null);
  const turnOn = useCallback(async () => {
    setSaid('');
    const on = await services.lookups.turnOn();
    if (on) {
      refocus.current = true;
      setSaid(LOOKUPS_ON);
    }
    return on;
  }, [services]);
  const off = view?.blocked === 'lookups-off';
  useEffect(() => {
    if (off || !refocus.current) return;
    refocus.current = false;
    (box.current ?? fallback.current)?.focus();
  }, [off, fallback]);
  let banner: ReactNode = null;
  if (view && page?.captureUrl) {
    if (off) banner = <LookupsOff capturedHere={capturedHere(captures, page.captureUrl)} turnOn={turnOn} openSettings={openSettings} />;
    else if (!view.blocked && view.object) banner = <CapturedBefore object={view.object} total={view.total} keyed={view.keyed === true} />;
  }
  // The status is out of flow (sr-only): it takes no gap in the tab's column.
  return (
    <>
      {banner && (
        <div ref={box} tabIndex={-1} className="flex flex-col outline-none">
          {banner}
        </div>
      )}
      <p role="status" className="sr-only">
        {said}
      </p>
    </>
  );
}

/**
 * The Element tab's pick: Pick element while none is staged; once picked,
 * the element's text and selector with Pick again and Clear. Nothing is
 * sent from here: the form's submit sends the staged element.
 */
function PickedElementSection({
  element,
  page,
  picking,
  onPick,
  onClear,
  id,
  focusPick,
  onFocused,
}: {
  element: StagedElement | null;
  page: Page | null;
  picking: boolean;
  onPick: () => void;
  onClear: () => void;
  id: string;
  /**
   * Focus the pick button once: after Clear or a pick, the button that had
   * focus is gone or was disabled. `onFocused` tells the form it was used.
   */
  focusPick: boolean;
  onFocused: () => void;
}) {
  // Moved once, when the pick has ended: a re-pick keeps the same button mounted.
  const pickRef = useRef<HTMLButtonElement>(null);
  useEffect(() => {
    if (!focusPick || picking || !pickRef.current) return;
    pickRef.current.focus();
    onFocused();
  }, [focusPick, picking, element, onFocused]);
  const pick = (label: string) => (
    <Button
      type="button"
      variant="outline"
      size="sm"
      className="self-start"
      disabled={picking || !page?.captureUrl || page.tabId === undefined}
      aria-busy={picking || undefined}
      ref={pickRef}
      onClick={onPick}
    >
      {label}
    </Button>
  );
  if (element === null) return pick('Pick element');
  const here = pickedOn(element, page);
  return (
    <section aria-labelledby={`${id}-label`} aria-describedby={here ? undefined : `${id}-elsewhere`} className="grid gap-2 text-sm">
      <span id={`${id}-label`} className={LABEL}>
        Picked element
      </span>
      <p className="break-words whitespace-pre-line">{element.preview || '(no text)'}</p>
      <p className="text-xs break-all text-muted-foreground">{element.selector}</p>
      {!here && <Help id={`${id}-elsewhere`}>{PICKED_ELSEWHERE}</Help>}
      <div className="flex items-center gap-2">
        {pick('Pick again')}
        <Button type="button" variant="ghost" size="sm" onClick={onClear}>
          Clear
        </Button>
      </div>
    </section>
  );
}

const Refusal = ({ text }: { text: string }) => (
  <Alert variant="destructive">
    <AlertDescription>{text}</AlertDescription>
  </Alert>
);

/**
 * The capture form, the sidebar's start view, under the sidebar's
 * header: kind tabs Page / Selection / Element and the body; its submit
 * is drawn at the end of the panel footer, beside where captures go. The
 * Page tab shows what the server holds for the page (or why lookups are
 * off) and the page shows the ingest preview until submit; the Selection
 * tab previews the selected text. The submit reads `primaryLabel`: Update
 * where a page capture updates the page object, Capture otherwise. One
 * submit is one capture, sent at once. The stance starts at the default from options for
 * the kind (highlights: their own default) and the user can change or clear
 * it before sending; after a send the next capture starts from the defaults
 * again.
 */
export function CaptureForm({ services, draft: draftStore }: { services: FormServices; draft?: FormDraftStore }) {
  const ids = useId();
  const savedStances = useStanceDefaults(services);
  const owner = useIsOwner();
  const page = useActivePage(services);

  // Kept outside the form: opening a related object and coming back keeps it.
  const [draft, updateDraft] = useFormDraft(draftStore);
  const { kind, pickedStance, hint, note, element } = draft;
  const setKind = (v: ExtractKind) => updateDraft({ kind: v });
  const setPickedStance = (v: Partial<Record<ExtractKind, Stance | null>>) => updateDraft({ pickedStance: v });
  const setHint = (v: string) => updateDraft({ hint: v });
  const setNote = (v: string) => updateDraft({ note: v });
  const view = useThisPage().data;
  const pageTab = useRef<HTMLDivElement>(null);
  const readSelection = useCallback((tabId: number) => services.capture.selection(tabId), [services]);
  const peek = useSelectionPeek(readSelection, kind === 'selection' && page?.captureUrl ? page.tabId : undefined, page?.url);
  const navigate = useNavigate();
  const related = useRelated({
    tabId: page?.captureUrl ? page.tabId : undefined,
    url: page?.url ?? '',
    mentions: parseHint(hint).mentions,
    content: note.trim(),
  });
  const [submitted, setSubmitted] = useState(false);
  const [status, setStatus] = useState<Status>({ kind: 'idle' });
  const [picking, setPicking] = useState(false);
  const [focusPick, setFocusPick] = useState(false);
  const focusUsed = useCallback(() => setFocusPick(false), []);

  // Read for suggestions and the unreadable notice only: the worker stamps the profile.
  const { profile, unreadable } = useActiveProfile();
  // What the server reported a draft would reach; a hosted model keeps suggest match-only.
  const [backends, setBackends] = useState<Backends>({ model: null, embedding: null });
  const about = { tabId: page?.captureUrl ? page.tabId : undefined, profile };
  const suggestions = useSuggestedChips(services.suggest, { ...about, url: page?.url ?? '' }, setBackends);
  const hintCompletions = usePrefixCompletions(services.suggest, about, setBackends);
  const noteCompletions = usePrefixCompletions(services.suggest, about, setBackends);
  // "Create … as new" picks, marked new while their field holds them, until sent.
  const created = useCreatedValues();
  const shown = new Set(suggestions.chips.map((c) => c.value.toLowerCase()));
  const newInHints = created.chipsIn(hint).filter((c) => !shown.has(c.value.toLowerCase()));
  const fallbackStance = kind === 'selection' ? savedStances.highlight : savedStances.page;
  const stance = kind in pickedStance ? (pickedStance[kind] ?? null) : fallbackStance;
  const sending = status.kind === 'sending';
  // A selection needs the first read answered and text selected (when the
  // page could be read); an element, one picked on the shown page.
  const ready =
    !!page?.captureUrl &&
    page.tabId !== undefined &&
    (kind !== 'selection' || selectionSendable(peek)) &&
    (kind !== 'element' || (element !== null && pickedOn(element, page)));
  // The page is previewed while Page would capture it: not while sending,
  // nor after a send until the next edit.
  const previewing = kind === 'page' && !!page?.captureUrl && status.kind !== 'sending' && status.kind !== 'done';
  useIngestPreview(services.preview, previewing ? page?.tabId : undefined, page?.url);

  /** Any edit clears the last outcome. */
  const edit =
    <T,>(set: (v: T) => void) =>
    (v: T) => {
      set(v);
      if (status.kind === 'done' || status.kind === 'error') setStatus({ kind: 'idle' });
    };

  /**
   * Pick element: start the picker in the shown tab and stage what the
   * user clicks, replacing any staged element. Nothing is sent.
   */
  async function pick() {
    if (!page?.captureUrl || page.tabId === undefined || picking) return;
    const tabId = page.tabId;
    // First, before any await: Firefox drops the user action after one.
    const asked = services.clipAccess.request(page.url);
    setPicking(true);
    if (status.kind === 'done' || status.kind === 'error') setStatus({ kind: 'idle' });
    await asked.catch(() => false);
    try {
      updateDraft({ element: { ...(await services.capture.pick(tabId)), tabId } });
      setFocusPick(true);
    } catch (e) {
      // Esc in the page (or a new pick) ended the picker: the user's choice, not a failure.
      if (!isPickCancelled(e)) setStatus({ kind: 'error', text: messageOf(e) });
    } finally {
      setPicking(false);
    }
  }

  async function submit() {
    setSubmitted(true);
    if (!ready || sending) return;
    // A capture needs the content script on the site.
    const asked = services.clipAccess.request(page.url);
    setStatus({ kind: 'sending' });
    // Refused or not shown, the capture still goes: the worker refuses it
    // (GrantDenied) with its fixed reason.
    await asked.catch(() => false);
    // Feedback is the owner's: the server refuses a capture carrying another caller's.
    const feedback = owner ? suggestions.feedback() : [];
    try {
      const selector = kind === 'element' ? element?.selector : undefined;
      await send({ kind, tabId: page?.tabId, hint, note, stance, feedback, selector }, services);
      setStatus({ kind: 'done', text: DONE });
      updateDraft({ hint: '', note: '', pickedStance: {}, ...(kind === 'element' ? { element: null } : {}) });
      suggestions.reset();
      created.reset();
      setSubmitted(false);
    } catch (e) {
      setStatus({ kind: 'error', text: messageOf(e) });
    }
  }

  return (
    <form
      id={`${ids}-form`}
      aria-labelledby={`${ids}-title`}
      className="flex min-w-0 flex-col gap-3"
      onSubmit={(e) => {
        e.preventDefault();
        void submit();
      }}
    >
      <Card className="gap-4">
        {/* Named for the form; the server sits in the panel header, the target in its footer. */}
        <CardHeader className="sr-only">
          <CardTitle id={`${ids}-title`} role="heading" aria-level={1}>
            Capture
          </CardTitle>
        </CardHeader>
        <CardContent className="flex flex-col gap-4">
          <Tabs value={kind} onValueChange={edit((v: string) => setKind(v as ExtractKind))}>
            <TabsList className="w-full">
              {KINDS.map((k) => (
                <TabsTrigger key={k.kind} value={k.kind}>
                  {k.tab}
                </TabsTrigger>
              ))}
            </TabsList>
            {KINDS.map((k) => (
              <TabsContent key={k.kind} value={k.kind}>
                {k.kind === 'page' ? (
                  <div ref={pageTab} tabIndex={-1} className="flex flex-col gap-3.5 outline-none">
                    <PageSummary page={page} />
                    <PageBanner services={services} page={page} fallback={pageTab} />
                  </div>
                ) : k.kind === 'selection' ? (
                  <div className="flex flex-col gap-3.5">
                    <PageSummary page={page} />
                    {page?.captureUrl && <SelectionPreview peek={peek} />}
                  </div>
                ) : k.kind === 'element' ? (
                  <div className="flex flex-col gap-4">
                    <PageSummary page={page} />
                    <PickedElementSection
                      element={element}
                      page={page}
                      picking={picking}
                      onPick={() => void pick()}
                      onClear={() => {
                        setFocusPick(true);
                        edit((v: null) => updateDraft({ element: v }))(null);
                      }}
                      id={`${ids}-picked`}
                      focusPick={focusPick}
                      onFocused={focusUsed}
                    />
                  </div>
                ) : null}
              </TabsContent>
            ))}
          </Tabs>
          <Field>
            <HintField
              value={hint}
              onChange={edit(setHint)}
              forceValidate={submitted}
              completions={hintCompletions}
              onCreate={created.onCreate}
            />
            <TagChips chips={newInHints} label="New in hints" />
            <SuggestedChips
              chips={suggestions.chips}
              onAccept={(value) => {
                const row = suggestions.accept(value);
                if (row) edit(setHint)(withToken(hint, row.value));
              }}
              onDismiss={suggestions.dismiss}
            />
            {backends.model === 'hosted' && <Help>{MATCH_ONLY_HOSTED}</Help>}
          </Field>
          <Field>
            <Autocomplete
              label="Note (optional)"
              multiline
              value={note}
              describedBy={`${ids}-note-hint`}
              onChange={edit(setNote)}
              items={noteCompletions.items}
              onQuery={noteCompletions.onQuery}
              onCreate={created.onCreate}
            />
            <Help id={`${ids}-note-hint`}>{owner ? OWNER_NOTE_HINT : RESTRICTED_NOTE_HINT}</Help>
            <TagChips chips={created.chipsIn(note)} label="New in note" />
          </Field>
          <Field>
            <span id={`${ids}-stance`} className={LABEL}>
              Stance
            </span>
            <StancePicker
              size="compact"
              value={stance}
              labelledBy={`${ids}-stance`}
              onChange={(v) => edit(setPickedStance)({ ...pickedStance, [kind]: v })}
            />
          </Field>
          <RelatedSection
            answer={related.answer}
            isLoading={related.isLoading}
            onOpen={(id) => navigate({ kind: 'object', id })}
          />
          {unreadable && <Help>{UNAVAILABLE_TEXT.defaultProfile}</Help>}
        </CardContent>
        {/* Where it goes and the submit sit in the panel footer: the target there, this button at its end. */}
        <FooterAction>
          <Button type="submit" form={`${ids}-form`} size="lg" disabled={!ready || sending} aria-busy={sending || undefined}>
            {primaryLabel(kind, view, page?.captureUrl)}
          </Button>
        </FooterAction>
      </Card>
      {(status.kind === 'done' || status.kind === 'error') && (
        <Alert role={status.kind === 'done' ? 'status' : 'alert'} variant={status.kind === 'done' ? 'default' : 'destructive'}>
          {status.text}
        </Alert>
      )}
    </form>
  );
}
