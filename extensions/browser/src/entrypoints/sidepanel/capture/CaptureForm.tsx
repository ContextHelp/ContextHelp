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
import type { CaptureService, ExtractKind, PickedElement } from '../../../services/contracts';
import { normalizeUrl } from '../../../url/normalize';
import type { FormPreview } from '../../../services/preview';
import { UNAVAILABLE_TEXT } from '../../../models/settings';
import type { SettingsView } from '../../../worker/settings';
import { StancePicker } from '../../../ui/composites/StancePicker';
import { Alert, AlertDescription } from '../../../ui/primitives/alert';
import { Button } from '../../../ui/primitives/button';
import { CardTitle } from '../../../ui/primitives/card';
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
import { viewOfPage } from './primary';
import { SelectionPreview, selectionSendable, useSelectionPeek } from './SelectionPreview';
import { Field, Help, LABEL } from './field';
import { HintField } from './HintField';
import { ElementSection, PICKED_ELSEWHERE, type ElementFocus } from './ElementSection';
import { NothingToSend, Refused, send, type Senders } from './send';
import { submitLabel } from './submit-label';
import { MAX_CAPTURE_ELEMENTS } from '../../../models/selection-draft';

export { PICKED_ELSEWHERE };

/** What the form calls: the worker's services and the browser's active tab. */
export interface FormServices extends Senders {
  /** As `Senders`, plus the Element tab's pick and its stop, and the Selection tab's read (nothing staged or sent). */
  capture: Senders['capture'] & Pick<CaptureService, 'pick' | 'stopPick' | 'selection'>;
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

/** Whether `element` was picked on `page`: the same tab, at the same URL. */
const pickedOn = (element: StagedElement, page: Page | null): boolean =>
  !!page?.captureUrl && element.tabId === page.tabId && normalizeUrl(element.url) === page.captureUrl;

/** The element picker was cancelled (Esc, Done); matched by name, as it crosses messaging as plain data. */
const isPickCancelled = (e: unknown): boolean => (e as { name?: unknown } | null)?.name === 'PickerCancelled';
/** Clear on the picker bar; matched by name likewise. */
const isPickCleared = (e: unknown): boolean => (e as { name?: unknown } | null)?.name === 'PickerCleared';
/** A round left idle, still up on the page: asked again. Matched by name likewise. */
const isPickIdle = (e: unknown): boolean => (e as { name?: unknown } | null)?.name === 'PickerIdle';

/** Whether `page` is still the one `shown` was: the same tab, at the same URL. */
const samePage = (page: Page | null, shown: Page): boolean => !!page && page.tabId === shown.tabId && page.captureUrl === shown.captureUrl;

/**
 * The picking in progress: the page it runs on, `stopped` once Done, Esc,
 * a change of the shown page or a failure ends it, `gone` once the form is.
 */
interface PickRun {
  shown: Page;
  stopped: boolean;
  gone: boolean;
}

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
 * tab previews the selected text; the Element tab stages the elements
 * picked, all sent as one capture. The submit reads `submitLabel`: Update
 * where a page capture updates the page object, the Element tab's state
 * while picking, Capture otherwise. One submit is one capture, sent at
 * once. The stance starts at the default from options for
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
  const { kind, pickedStance, hint, note, elements } = draft;
  const setKind = (v: ExtractKind) => updateDraft({ kind: v });
  const setPickedStance = (v: Partial<Record<ExtractKind, Stance | null>>) => updateDraft({ pickedStance: v });
  const setHint = (v: string) => updateDraft({ hint: v });
  const setNote = (v: string) => updateDraft({ note: v });
  /** Focus is in the hints, note, stance or related fields. */
  const [typing, setTyping] = useState(false);
  useEffect(() => setTyping(false), [kind]);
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
  const [atLimit, setAtLimit] = useState(false);
  const [elementFocus, setElementFocus] = useState<ElementFocus>(null);
  const focusUsed = useCallback(() => setElementFocus(null), []);
  // The loop of picks reads the list and the shown page as they are now, not as they were when it started.
  const elementsRef = useRef(elements);
  elementsRef.current = elements;
  const pageRef = useRef(page);
  pageRef.current = page;
  const pickRun = useRef<PickRun | null>(null);
  /** End the picking in progress, if any: the loop asks for no further pick, and the pick in the tab ends. */
  const stopPicking = useCallback(() => {
    const run = pickRun.current;
    if (!run || run.stopped) return;
    run.stopped = true;
    if (run.shown.tabId !== undefined) void services.capture.stopPick(run.shown.tabId).catch(() => undefined);
  }, [services]);
  // The panel going away stops the pick in the tab; nothing it answers after is written.
  useEffect(
    () => () => {
      if (pickRun.current) pickRun.current.gone = true;
      stopPicking();
    },
    [stopPicking],
  );
  // Another tab, or another page in this one: picking ends where it ran.
  useEffect(() => {
    const run = pickRun.current;
    if (run && !samePage(page, run.shown)) stopPicking();
  }, [page, stopPicking]);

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
  // page could be read); elements, all picked on the shown page.
  const elementsHere = elements.length > 0 && elements.every((e) => pickedOn(e, page));
  const label = submitLabel(kind, { staged: elements.length, picking }, view, page?.captureUrl);
  // Element asks for hints, a note and a stance once something is staged and
  // picking is done; Selection once there is text to send (the prompt alone before).
  // Shown fields stay while focus is in them: a page selection that clears
  // mid-note does not take the field (and its focus) away.
  const fields =
    kind === 'element' ? elements.length > 0 && !picking : kind === 'selection' ? selectionSendable(peek) || typing : true;
  const ready =
    !!page?.captureUrl &&
    page.tabId !== undefined &&
    !label.disabled &&
    (kind !== 'selection' || selectionSendable(peek)) &&
    (kind !== 'element' || elementsHere);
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
   * Pick an element: pick in the shown tab, one element at a time, until
   * Done picking, Esc or Done on the page, or the shown page changes. Each
   * pick joins the list, or leaves it when it was staged (the page says
   * which); Clear on the bar empties it. Elements picked on another page
   * are dropped at the first pick here. A round left idle is asked again.
   * Nothing is sent; nothing is written once the page changed or the form
   * is gone.
   */
  async function pick() {
    if (!page?.captureUrl || page.tabId === undefined || picking) return;
    const tabId = page.tabId;
    const shown = page;
    // First, before any await: Firefox drops the user action after one.
    const asked = services.clipAccess.request(page.url);
    const run: PickRun = { shown, stopped: false, gone: false };
    pickRun.current = run;
    setPicking(true);
    if (status.kind === 'done' || status.kind === 'error') setStatus({ kind: 'idle' });
    /** Whether what a pick answers may still be written: the form is here, on the page it picked on. */
    const writable = () => !run.gone && samePage(pageRef.current, shown);
    try {
      await asked.catch(() => false);
      while (!run.stopped) {
        const here = elementsRef.current.filter((e) => pickedOn(e, shown));
        let picked: PickedElement;
        try {
          picked = await services.capture.pick(
            tabId,
            here.map((e) => e.selector),
          );
        } catch (e) {
          if (isPickIdle(e)) continue;
          if (!isPickCleared(e)) throw e;
          if (!writable()) break;
          setAtLimit(false);
          updateDraft({ elements: [] });
          elementsRef.current = [];
          continue;
        }
        if (!writable()) break;
        // The page names the staged element clicked, as it resolves the selectors now.
        const at = picked.stagedIndex ?? here.findIndex((e) => e.selector === picked.selector);
        let next: StagedElement[];
        if (at >= 0) next = here.filter((_, i) => i !== at);
        else if (here.length >= MAX_CAPTURE_ELEMENTS) {
          setAtLimit(true);
          next = here;
        } else {
          // Its place in this round's list means nothing in the next.
          const { selector, url, title, preview, label } = picked;
          next = [...here, { selector, url, title, preview, label, tabId }];
        }
        if (at >= 0) setAtLimit(false);
        updateDraft({ elements: next });
        elementsRef.current = next;
      }
    } catch (e) {
      // Esc or Done ended the picking: the user's choice, not a failure.
      // Picking ended here already (a page change) says nothing either.
      if (!isPickCancelled(e)) {
        const failed = !run.stopped && !run.gone;
        // A failure leaves no picker up on the page.
        stopPicking();
        if (failed) setStatus({ kind: 'error', text: messageOf(e) });
      }
    } finally {
      if (pickRun.current === run) pickRun.current = null;
      if (!run.gone) {
        setPicking(false);
        setElementFocus({ to: 'pick' });
      }
    }
  }

  /** Done picking: the pick in the tab ends as Done on the page does; the loop then stops. */
  const donePicking = stopPicking;

  /** Take row `index` out; focus goes to the row now there, the one before it, or the pick button. */
  function removeElement(index: number) {
    const next = elements.filter((_, i) => i !== index);
    setAtLimit(false);
    edit((v: StagedElement[]) => updateDraft({ elements: v }))(next);
    setElementFocus(next.length === 0 ? { to: 'pick' } : { to: 'remove', index: Math.min(index, next.length - 1) });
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
      const selectors = kind === 'element' ? elements.map((e) => e.selector) : undefined;
      await send({ kind, tabId: page?.tabId, hint, note, stance, feedback, selectors }, services);
      setStatus({ kind: 'done', text: DONE });
      updateDraft({ hint: '', note: '', pickedStance: {}, ...(kind === 'element' ? { elements: [] } : {}) });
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
      className="flex min-w-0 flex-col gap-3.5"
      onSubmit={(e) => {
        e.preventDefault();
        void submit();
      }}
    >
      {/* On the panel itself, no card. Named for the form; the server sits in the panel header, the target in its footer. */}
      <CardTitle id={`${ids}-title`} role="heading" aria-level={1} className="sr-only">
        Capture
      </CardTitle>
      <Tabs value={kind} onValueChange={edit((v: string) => setKind(v as ExtractKind))} className="gap-3.5">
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
                {/* The selected text alone; the page only when it cannot be captured (why not). */}
                {page?.captureUrl ? <SelectionPreview peek={peek} /> : <PageSummary page={page} />}
              </div>
            ) : k.kind === 'element' ? (
              page === null ? (
                <Skeleton role="status" aria-label="Loading" className="h-10 w-full" />
              ) : (
                <div className="flex flex-col gap-4">
                  {!page.captureUrl && <Refusal text={PAGE_REFUSED} />}
                  <ElementSection
                    elements={elements}
                    picking={picking}
                    pickOff={!page.captureUrl || page.tabId === undefined}
                    elsewhere={elements.length > 0 && !elementsHere}
                    atLimit={atLimit}
                    onPick={() => void pick()}
                    onDone={donePicking}
                    onRemove={removeElement}
                    onClearAll={() => {
                      setAtLimit(false);
                      setElementFocus({ to: 'pick' });
                      edit((v: StagedElement[]) => updateDraft({ elements: v }))([]);
                    }}
                    id={`${ids}-elements`}
                    focus={elementFocus}
                    onFocused={focusUsed}
                  />
                </div>
              )
            ) : null}
          </TabsContent>
        ))}
      </Tabs>
      {fields && (
        <div
          className="contents"
          onFocus={() => setTyping(true)}
          onBlur={(e) => {
            if (!e.currentTarget.contains(e.relatedTarget as Node | null)) setTyping(false);
          }}
        >
      <Field>
        <HintField
          label={kind === 'element' && elements.length > 1 ? `Hints · applied to all ${elements.length}` : undefined}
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
          label="Note"
          aside={owner ? '(optional, private to you)' : '(optional)'}
          multiline
          value={note}
          {...(owner ? {} : { describedBy: `${ids}-note-hint` })}
          onChange={edit(setNote)}
          items={noteCompletions.items}
          onQuery={noteCompletions.onQuery}
          onCreate={created.onCreate}
        />
        {!owner && <Help id={`${ids}-note-hint`}>{RESTRICTED_NOTE_HINT}</Help>}
        <TagChips chips={created.chipsIn(note)} label="New in note" />
      </Field>
      <Field>
        <span id={`${ids}-stance`} className={LABEL}>
          Stance <span className="font-normal text-muted-foreground">(optional)</span>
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
        </div>
      )}
      {unreadable && <Help>{UNAVAILABLE_TEXT.defaultProfile}</Help>}
      {/* Where it goes and the submit sit in the panel footer: the target there, this button at its end. */}
      <FooterAction>
        <Button type="submit" form={`${ids}-form`} size="lg" className="h-[38px] rounded-[9px] px-[18px] font-semibold" disabled={!ready || sending} aria-busy={sending || undefined}>
          {label.text}
        </Button>
      </FooterAction>
      {(status.kind === 'done' || status.kind === 'error') && (
        <Alert role={status.kind === 'done' ? 'status' : 'alert'} variant={status.kind === 'done' ? 'default' : 'destructive'}>
          {status.text}
        </Alert>
      )}
    </form>
  );
}
