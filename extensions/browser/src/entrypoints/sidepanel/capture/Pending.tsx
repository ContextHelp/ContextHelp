import { X } from 'lucide-react';
import { useState } from 'react';
import { usePrefixCompletions } from '../../../assist/Autocomplete';
import type { SuggestService } from '../../../assist/suggest';
import { usePending } from '../../../data/pending-hooks';
import { parseHint } from '../../../hint';
import { CONFIRM_ITEMS_ABOVE, confirmItemsText } from '../../../models/item-draft';
import type { CarryInput, PendingCapture } from '../../../services/pending';
import { StanceBadge } from '../../../ui/composites/StanceBadge';
import { TagChips, type Chip } from '../../../ui/composites/TagChips';
import { Alert, AlertDescription } from '../../../ui/primitives/alert';
import { Button } from '../../../ui/primitives/button';
import { Card, CardContent, CardFooter, CardHeader } from '../../../ui/primitives/card';
import { ReadError, ViewTitle } from '../../../routes/views/shared';
import { useActivePage, type ActivePageSource } from './active-page';
import { HintField } from './HintField';
import { Scope } from './Scope';

/** A pending capture's line: the quoted passage, else the page title. */
const labelOf = (c: PendingCapture): string => c.quote ?? c.title;

const ignoreBackends = () => undefined;

const unique = (xs: readonly string[]) => [...new Set(xs)];

/** The carry as chips: hints as `#hint`, mentions as typed. */
function chipsOf(carry: CarryInput): Chip[] {
  return [...carry.hints.map((h) => `#${h}`), ...carry.mentions].map((value) => ({ value, state: 'accepted' }));
}

function without(carry: CarryInput, chip: string): CarryInput {
  return chip.startsWith('#')
    ? { ...carry, hints: carry.hints.filter((h) => h !== chip.slice(1)) }
    : { ...carry, mentions: carry.mentions.filter((m) => m !== chip) };
}

/**
 * Pending captures of the page in the shown tab (capture mode, M3): each
 * with × to remove it, Discard all, carry-over chips applied to every one
 * of them, and a footer naming the target profile beside "Capture N", which
 * sends them all as one batch. While list items are pending, the Scope
 * block above the list offers the rest of the page's items. Nothing here is sent before "Capture N".
 * "Capture N" with more than 50 items, and "All M on this page" with M
 * over 50, ask first with the count and the server's embedder kind (NFR-8).
 * Shows nothing while none are pending. The carry field completes `#`/`@`
 * tokens through the worker's prefix lookup, about the target profile.
 */
export function Pending({ tabId, suggest }: { tabId: number | undefined; suggest?: Pick<SuggestService, 'prefix'> }) {
  const pending = usePending(tabId);
  const [hint, setHint] = useState('');
  /** The question before more than 50 items at once: which action, and how many. */
  const [asking, setAsking] = useState<{ action: 'stage' | 'capture'; count: number } | null>(null);
  const completions = usePrefixCompletions(suggest, { tabId, profile: pending.view?.profile || null }, ignoreBackends);
  const { view } = pending;
  if (pending.error != null) return <ReadError error={pending.error} />;
  if (!view) return null;
  const n = view.captures.length;
  const itemCount = view.captures.filter((c) => c.kind === 'item').length;

  const capture = () => {
    if (itemCount > CONFIRM_ITEMS_ABOVE) setAsking({ action: 'capture', count: itemCount });
    else void pending.capture();
  };
  const selectAll = () => {
    const onPage = view.scope?.onPage ?? 0;
    if (onPage > CONFIRM_ITEMS_ABOVE) setAsking({ action: 'stage', count: onPage });
    else void pending.selectAllItems();
  };
  const yes = () => {
    if (!asking) return;
    setAsking(null);
    void (asking.action === 'capture' ? pending.capture(true) : pending.selectAllItems(true));
  };

  const addCarry = () => {
    const { hints, mentions } = parseHint(hint);
    if (hints.length + mentions.length === 0) return;
    void pending.setCarry({
      hints: unique([...view.carry.hints, ...hints]),
      mentions: unique([...view.carry.mentions, ...mentions]),
    });
    setHint('');
  };

  return (
    <Card className="gap-3 py-4">
      <CardHeader className="flex items-center justify-between gap-2 px-4">
        <ViewTitle>Pending · not sent yet</ViewTitle>
        <Button type="button" variant="ghost" size="sm" onClick={() => void pending.discardAll()}>
          Discard all
        </Button>
      </CardHeader>
      <CardContent className="flex min-w-0 flex-col gap-3 px-4">
        {view.scope && <Scope scope={view.scope} onSelectAll={selectAll} asking={asking !== null} />}
        <div role="list" aria-label="Pending captures" className="divide-y">
          {view.captures.map((c) => (
            <div role="listitem" key={c.id} className="flex min-w-0 items-start gap-2 py-2">
              <div className="flex min-w-0 flex-1 flex-col gap-1">
                <span className="min-w-0 truncate text-sm font-medium text-foreground">{labelOf(c)}</span>
                {c.stance && <StanceBadge stance={c.stance} className="self-start" />}
                {c.note && <p className="break-words text-xs text-muted-foreground">{c.note}</p>}
              </div>
              <Button
                type="button"
                variant="ghost"
                size="icon-xs"
                aria-label={`Remove "${labelOf(c)}"`}
                onClick={() => void pending.remove(c.id)}
              >
                <X aria-hidden />
              </Button>
            </div>
          ))}
        </div>
        <form
          className="flex min-w-0 flex-col gap-2"
          onSubmit={(e) => {
            e.preventDefault();
            addCarry();
          }}
        >
          <HintField label="Carry over" value={hint} onChange={setHint} completions={completions} />
          <Button type="submit" variant="outline" size="sm" className="self-start">
            Add
          </Button>
        </form>
        <TagChips
          chips={chipsOf(view.carry)}
          label="Applied to every pending capture"
          onRemove={(chip) => void pending.setCarry(without(view.carry, chip))}
        />
        {asking && (
          <Alert role="status">
            <AlertDescription>
              <p>{confirmItemsText(asking.action, asking.count, view.embedding)}</p>
              <div className="flex items-center gap-2">
                {/* Focus moves to the question: it sits above the footer that asked. */}
                <Button type="button" variant="ghost" size="sm" autoFocus onClick={() => setAsking(null)}>
                  Cancel
                </Button>
                <Button type="button" size="sm" onClick={yes}>
                  {asking.action === 'capture' ? 'Capture' : 'Select'} {asking.count}
                </Button>
              </div>
            </AlertDescription>
          </Alert>
        )}
        {pending.failure && (
          <Alert variant="destructive">
            <AlertDescription>{pending.failure}</AlertDescription>
          </Alert>
        )}
      </CardContent>
      <CardFooter className="flex items-center justify-between gap-2 px-4">
        <p className="min-w-0 truncate text-xs text-muted-foreground">
          into <span className="font-medium text-foreground">{view.profile || 'default profile'}</span> · {n} pending
        </p>
        <Button type="button" disabled={asking !== null} onClick={capture}>
          Capture {n}
        </Button>
      </CardFooter>
    </Card>
  );
}

/** `Pending` for the tab the sidebar shows, followed as the active tab changes. */
export function ActivePending({ services }: { services: ActivePageSource & { suggest?: Pick<SuggestService, 'prefix'> } }) {
  const page = useActivePage(services);
  return <Pending tabId={page?.tabId} suggest={services.suggest} />;
}
