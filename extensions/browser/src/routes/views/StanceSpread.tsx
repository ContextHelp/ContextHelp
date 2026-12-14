import type { ReactNode } from 'react';
import type { StanceTally } from '../../data/source';
import { StanceBar } from '../../ui/composites/StanceBar';
import { Button } from '../../ui/primitives/button';
import { STANCE_AGAINST, STANCE_FOR, type Stance } from '../../ui/stance';
import { ENTITY_URI, MAX_PARAM } from '../targets';

/**
 * The search a spread count stands for: the objects mentioning the entity
 * (`mention=="ctxt://entity/<slug>"`), narrowed to `stances` with
 * `;stance=in=(…)` when given. The server's spread counts exactly these
 * searches' totals (S-15).
 */
export function spreadQuery(slug: string, stances?: readonly Stance[]): string {
  const mention = `mention=="${ENTITY_URI}${slug}"`;
  return stances && stances.length ? `${mention};stance=in=(${stances.join(',')})` : mention;
}

const sum = (by: StanceTally, stances: readonly Stance[]) => stances.reduce((n, s) => n + by[s], 0);

export interface StanceSpreadProps {
  /** The mention's entity slug. */
  slug: string;
  total: number;
  byStance: StanceTally;
  /** Runs a search in this surface (the panel's browse route). */
  onSearch: (q: string) => void;
}

/**
 * The caller's stance spread for a mention on the page (S-15): the entity,
 * a stance bar, and "15 captures · 8 for, 3 against", each count a link to
 * the search it counts. A count of zero, or a search too long for a route,
 * is plain text.
 */
export function StanceSpread({ slug, total, byStance, onSearch }: StanceSpreadProps) {
  const link = (label: string, n: number, stances?: readonly Stance[]): ReactNode => {
    const q = spreadQuery(slug, stances);
    if (n === 0 || q.length > MAX_PARAM) return <span>{label}</span>;
    return (
      <Button type="button" variant="link" size="sm" className="h-auto px-0 text-xs" onClick={() => onSearch(q)}>
        {label}
      </Button>
    );
  };
  const pro = sum(byStance, STANCE_FOR);
  const con = sum(byStance, STANCE_AGAINST);
  return (
    <div className="flex min-w-0 flex-col gap-1">
      <div className="flex min-w-0 flex-wrap items-baseline gap-x-1 text-xs text-muted-foreground">
        <span className="font-mono text-foreground">@{slug}</span>
        {link(`${total} ${total === 1 ? 'capture' : 'captures'}`, total)}
        <span>·</span>
        <span className="inline-flex items-baseline">
          {link(`${pro} for`, pro, STANCE_FOR)}
          <span>,</span>
        </span>
        {link(`${con} against`, con, STANCE_AGAINST)}
      </div>
      <StanceBar counts={byStance} />
    </div>
  );
}
