import { useState, type KeyboardEvent } from 'react';
import { Check, ChevronsUpDown } from 'lucide-react';
import type { Profile } from '../../api/types';
import { cn } from '../lib/cn';
import { Button } from '../primitives/button';
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuLabel,
  DropdownMenuShortcut,
  DropdownMenuTrigger,
} from '../primitives/dropdown-menu';

export type HealthTone = 'ok' | 'warn' | 'error' | 'unknown';

export interface ProfileSwitcherProps {
  profiles: Profile[];
  /** Slug of the active profile; null or unknown shows "No profile". */
  active: string | null;
  onSelect: (slug: string) => void;
  /** Connection health shown as a dot with a text label for screen readers. */
  health: { tone: HealthTone; label: string };
  /** Controlled open state (a page-level shortcut can open it); uncontrolled when omitted. */
  open?: boolean;
  onOpenChange?: (open: boolean) => void;
  className?: string;
}

const DOT: Record<HealthTone, string> = {
  ok: 'bg-success',
  warn: 'bg-warning',
  error: 'bg-destructive',
  unknown: 'bg-muted-foreground',
};

function initial(slug: string): string {
  return (slug.match(/[a-z0-9]/i)?.[0] ?? '?').toUpperCase();
}

/** Active profile (initial + name) with health dot; the list picks with click or keys 1–9. */
export function ProfileSwitcher({
  profiles,
  active,
  onSelect,
  health,
  open,
  onOpenChange,
  className,
}: ProfileSwitcherProps) {
  const [ownOpen, setOwnOpen] = useState(false);
  const isOpen = open ?? ownOpen;
  const setOpen = (next: boolean) => {
    if (open === undefined) setOwnOpen(next);
    onOpenChange?.(next);
  };
  const current = profiles.find((p) => p.slug === active);

  function pick(slug: string) {
    onSelect(slug);
    setOpen(false);
  }

  function onKeyDown(e: KeyboardEvent<HTMLDivElement>) {
    const i = Number(e.key) - 1;
    if (!Number.isInteger(i) || i < 0 || i > 8 || !profiles[i]) return;
    e.preventDefault();
    pick(profiles[i].slug);
  }

  return (
    <DropdownMenu open={isOpen} onOpenChange={setOpen}>
      <DropdownMenuTrigger asChild>
        <Button
          variant="ghost"
          size="sm"
          className={cn('max-w-full min-w-0 justify-start', className)}
          aria-label={`Profile: ${current?.slug ?? 'none'}. ${health.label}`}
        >
          <span
            aria-hidden
            className="inline-flex size-5 shrink-0 items-center justify-center rounded-sm bg-primary text-xs font-semibold text-primary-foreground"
          >
            {current ? initial(current.slug) : '–'}
          </span>
          <span className="truncate">{current?.slug ?? 'No profile'}</span>
          <span
            aria-hidden
            data-health={health.tone}
            className={cn('size-2 shrink-0 rounded-full', DOT[health.tone])}
          />
          <ChevronsUpDown aria-hidden className="ml-auto text-muted-foreground" />
        </Button>
      </DropdownMenuTrigger>
      <DropdownMenuContent align="start" onKeyDown={onKeyDown} className="min-w-48">
        <DropdownMenuLabel>Profile</DropdownMenuLabel>
        {profiles.length === 0 && (
          <DropdownMenuItem disabled>No profiles on this server</DropdownMenuItem>
        )}
        {profiles.map((p, i) => (
          <DropdownMenuItem key={p.slug} onSelect={() => pick(p.slug)} title={p.description}>
            <span className="truncate">{p.slug}</span>
            {p.slug === active && <Check aria-label="active" className="size-4" />}
            {i < 9 && <DropdownMenuShortcut>{i + 1}</DropdownMenuShortcut>}
          </DropdownMenuItem>
        ))}
      </DropdownMenuContent>
    </DropdownMenu>
  );
}
