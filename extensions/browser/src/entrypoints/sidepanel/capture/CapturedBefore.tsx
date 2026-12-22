import { CircleCheck } from 'lucide-react';
import { useEffect, useId, useRef, useState } from 'react';
import type { KnowledgeObject } from '../../../api/types';
import { usePageCaptures, usePageRelated, useUiLink } from '../../../data/hooks';
import { toObjectSummary } from '../../../data/view';
import { useNavigate } from '../../../routes/router';
import { cn } from '../../../ui/lib/cn';
import { mentionSlug } from '../../../routes/targets';
import { Button } from '../../../ui/primitives/button';
import { CardTitle } from '../../../ui/primitives/card';
import { Skeleton } from '../../../ui/primitives/skeleton';
import { relativeTime } from '../../../ui/relative-time';

const plural = (n: number, one: string) => `${n} ${n === 1 ? one : `${one}s`}`;

/**
 * A mention as it reads: `@ns.name`. The server may send the slug as
 * `ns/name`; only the text changes, the route keeps the slug.
 */
export function mentionLabel(slug: string): string {
  return `@${slug.replace('/', '.')}`;
}

/** The mentions of `object` as `@ns.name` slugs, each once, in order. */
function mentionsOf(object: KnowledgeObject): string[] {
  const slugs = (object.mentions ?? []).map(mentionSlug).filter((s): s is string => s !== null);
  return [...new Set(slugs)];
}

/**
 * "Captured 9 months ago. 1 capture, 3 mentions linked." (no mentions:
 * "Captured 9 months ago. 1 capture."; no time known: "1 capture, 3 mentions linked.").
 */
export function capturedText(when: string, total: number, mentions: number): string {
  const counts = `${plural(total, 'capture')}${mentions ? `, ${plural(mentions, 'mention')} linked` : ''}.`;
  return when ? `Captured ${when}. ${counts}` : counts;
}

/** "9 months ago · 1 capture · 3 mentions" (no mentions: "9 months ago · 1 capture"). */
export function detailText(when: string, total: number, mentions: number): string {
  return [...(when ? [when] : []), plural(total, 'capture'), ...(mentions ? [plural(mentions, 'mention')] : [])].join(' · ');
}

export interface CapturedBeforeProps {
  /** The object the page's lookup found: the page object when `keyed`. */
  object: KnowledgeObject;
  /** How many objects carry the page. */
  total: number;
  keyed: boolean;
  /** Now, for the relative times (tests). */
  now?: number;
}

/** Secondary text on the raised details panel: the design's value light, the stronger value dark (the design's is under 4.5:1 there). */
const ON_PANEL = 'text-muted-foreground-raised';
const SUB = `text-label/4 font-semibold ${ON_PANEL}`;

/**
 * The Page tab's "Captured before" banner: when the page was captured and
 * how much is linked to it, with Details. Details (a disclosure) shows the
 * captures from the page, the object's mentions and its related objects,
 * and "Open in ctxt" when the server serves its UI; nothing more is read
 * until it opens. One toggle, moved from under the text to the title row
 * when open, keeping focus.
 */
export function CapturedBefore({ object, total, keyed, now }: CapturedBeforeProps) {
  const ids = useId();
  const [open, setOpen] = useState(false);
  const toggled = useRef(false);
  const toggle = useRef<HTMLButtonElement>(null);
  useEffect(() => {
    if (toggled.current) toggle.current?.focus();
  }, [open]);
  const when = relativeTime(object.created_at, now);
  const mentions = mentionsOf(object);
  const button = (
    <Button
      ref={toggle}
      type="button"
      variant="ghost"
      size="sm"
      aria-expanded={open}
      aria-controls={open ? `${ids}-details` : undefined}
      className={cn(
        'gap-1 px-1 text-success hover:bg-raised hover:text-success active:bg-raised',
        // Open, in the title row: its 24px hit height overhangs by 4px each way (the row keeps the
        // title's 18px line) and the text ends at the banner's padding, as drawn.
        // Closed, under the text: 30 tall, 7 above and below its 16px line.
        open ? '-my-1 h-auto min-h-6 px-0 py-0 text-label' : 'h-[30px] text-small/4',
      )}
      onClick={() => {
        toggled.current = true;
        setOpen((o) => !o);
      }}
    >
      {open ? 'Hide details' : 'Details'}
      {/* The design's text triangle, not an icon; left out of the name. */}
      <span aria-hidden>{open ? '▴' : '▾'}</span>
    </Button>
  );
  return (
    <section
      aria-labelledby={`${ids}-title`}
      className="flex flex-col gap-2.5 rounded-[10px] border border-success-border bg-success-bg p-3"
    >
      <div className="flex items-center gap-2">
        <CircleCheck aria-hidden className="size-4 shrink-0 text-success" strokeWidth={2.4} />
        <CardTitle id={`${ids}-title`} role="heading" aria-level={2} className="grow text-body leading-[18px] text-success">
          Captured before
        </CardTitle>
        {open && button}
      </div>
      <p className="text-small text-foreground">{open ? detailText(when, total, mentions.length) : capturedText(when, total, mentions.length)}</p>
      {open ? <Details id={`${ids}-details`} object={object} keyed={keyed} mentions={mentions} now={now} /> : <div className="flex">{button}</div>}
    </section>
  );
}

function Details({ id, object, keyed, mentions, now }: { id: string; object: KnowledgeObject; keyed: boolean; mentions: string[]; now?: number }) {
  const navigate = useNavigate();
  const ui = useUiLink();
  const captures = usePageCaptures();
  const related = usePageRelated(object.id);
  const row = toObjectSummary(object);
  const highlights = captures.data && !captures.data.blocked ? captures.data.items : [];
  const relatedRows = related.data && !related.data.blocked ? related.data.items : [];
  return (
    <div id={id} className="flex flex-col gap-2.5">
      <div className="flex min-w-0 flex-col gap-2 rounded-md bg-raised p-2.5">
        <CardTitle role="heading" aria-level={3} className={SUB}>Captures from this page</CardTitle>
        <div role="list" aria-label="Captures from this page" className="flex min-w-0 flex-col gap-2">
          <div role="listitem" className="flex min-w-0 items-center gap-2">
            <Chip>{keyed ? 'page' : row.type}</Chip>
            <Button
              type="button"
              variant={null}
              size={null}
              className="target-24 block min-w-0 shrink grow basis-0 justify-start rounded-sm text-left font-serif text-small leading-4 font-medium text-foreground hover:underline focus-visible:focus-ring"
              onClick={() => navigate({ kind: 'object', id: object.id })}
            >
              <span className="block truncate">{row.title}</span>
            </Button>
            <span className={`shrink-0 text-label ${ON_PANEL}`}>{relativeTime(object.created_at, now)}</span>
          </div>
          {highlights.map((h) => (
            <div role="listitem" key={h.id} className="flex min-w-0 items-center gap-2">
              <Chip>selection</Chip>
              <span title={h.quote} className="min-w-0 grow truncate font-serif text-small leading-4 text-foreground">
                {h.quote}
              </span>
              <span className={`shrink-0 text-label ${ON_PANEL}`}>{relativeTime(h.capturedAt, now)}</span>
            </div>
          ))}
        </div>
        {mentions.length > 0 && (
          <>
            <CardTitle role="heading" aria-level={3} className={SUB}>Mentions</CardTitle>
            <div role="list" aria-label="Mentions" className="flex flex-wrap gap-1.5">
              {mentions.map((slug) => (
                <div role="listitem" key={slug}>
                  <Button
                    type="button"
                    variant={null}
                    size={null}
                    className="target-24 h-auto rounded-full bg-info-bg px-2 py-[3px] text-label/4 font-medium text-foreground hover:underline focus-visible:focus-ring"
                    onClick={() => navigate({ kind: 'entity', slug })}
                  >
                    {mentionLabel(slug)}
                  </Button>
                </div>
              ))}
            </div>
          </>
        )}
        {(related.isLoading || relatedRows.length > 0) && (
          <>
            <CardTitle role="heading" aria-level={3} className={SUB}>Related</CardTitle>
            {related.isLoading ? (
              <Skeleton role="status" aria-label="Loading related" className="h-4 w-full" />
            ) : (
              <div role="list" aria-label="Related" className="flex min-w-0 flex-col gap-2">
                {relatedRows.map((o) => {
                  const r = toObjectSummary(o);
                  return (
                    <div role="listitem" key={o.id} className="min-w-0">
                      <Button
                        type="button"
                        variant={null}
                        size={null}
                        className="target-24 block max-w-full rounded-sm text-left font-serif text-small leading-4 font-normal text-foreground hover:underline focus-visible:focus-ring"
                        onClick={() => navigate({ kind: 'object', id: o.id })}
                      >
                        <span className="block truncate">
                          {r.title} <span className={ON_PANEL}>· {relativeTime(o.created_at, now)}</span>
                        </span>
                      </Button>
                    </div>
                  );
                })}
              </div>
            )}
          </>
        )}
      </div>
      {ui && (
        <div className="flex justify-end">
          <Button asChild variant="outline" size="sm" className="bg-raised text-small/4">
            <a href={ui} target="_blank" rel="noreferrer noopener">
              Open in ctxt
              <span className="sr-only"> (opens in a new tab)</span>
            </a>
          </Button>
        </div>
      )}
    </div>
  );
}

const Chip = ({ children }: { children: string }) => (
  <span className="shrink-0 rounded-full border border-border bg-card px-2 py-0.5 font-mono text-caption/4 font-medium text-foreground">
    {children}
  </span>
);
