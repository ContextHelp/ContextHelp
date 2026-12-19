import { useState, type KeyboardEvent } from 'react';
import { Check, ChevronDown } from 'lucide-react';
import type { Profile } from '../../api/types';
import { cn } from '../lib/cn';
import { Badge } from '../primitives/badge';
import { Button } from '../primitives/button';
import { Tooltip, TooltipContent, TooltipProvider, TooltipTrigger } from '../primitives/tooltip';
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuLabel,
  DropdownMenuSeparator,
  DropdownMenuShortcut,
  DropdownMenuTrigger,
} from '../primitives/dropdown-menu';

export interface ProfileSwitcherProps {
  profiles: Profile[];
  /** The profiles could not be read: the list says so (not "none"); the target still shows. */
  profilesFailed?: boolean;
  /** Slug of the active profile; null or unknown shows "No profile". */
  active: string | null;
  onSelect: (slug: string) => void;
  /** The saved server as the panel names it; null: none known (the profile shows alone). */
  server: string | null;
  /** The options default, marked in the list; null or omitted: none marked. */
  defaultProfile?: string | null;
  /** Offer "Make default" for the active profile while it is not the default; omitted: no offer. */
  onMakeDefault?: (slug: string) => void;
  /** The keyboard shortcut that opens the list, as the browser shows it; empty or omitted: no hint. */
  shortcut?: string;
  /** Controlled open state (a page-level shortcut can open it); uncontrolled when omitted. */
  open?: boolean;
  onOpenChange?: (open: boolean) => void;
  className?: string;
}

/** macOS shortcut symbols as the browser shows them, to aria-keyshortcuts key names. */
const KEY_NAMES: Record<string, string> = { '⌥': 'Alt', '⇧': 'Shift', '⌘': 'Meta', '⌃': 'Control' };

/** "⌥⇧P" or "Alt+Shift+P" as aria-keyshortcuts wants it ("Alt+Shift+P"). */
export function ariaShortcut(shown: string): string {
  const parts = shown.includes('+') ? shown.split('+') : [...shown];
  return parts.map((k) => KEY_NAMES[k] ?? (k === 'Ctrl' ? 'Control' : k === 'Command' ? 'Meta' : k)).join('+');
}

/** What the target line names while no profile is picked or set: the server's own default. */
export const SERVER_DEFAULT = 'default profile';

/**
 * Where captures go, as the footer shows it: "Saving to" over "server ›
 * profile", each one line cut with an ellipsis, the whole target in a
 * tooltip on hover and focus. It opens the profile list, which picks with
 * click or keys 1–9; Esc closes it and focus returns to the trigger. Can
 * save the active profile as the default.
 */
export function ProfileSwitcher({
  profiles,
  profilesFailed = false,
  active,
  onSelect,
  server,
  defaultProfile,
  onMakeDefault,
  shortcut,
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
  const target = [server, active ?? SERVER_DEFAULT].filter(Boolean).join(' › ');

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
      <TooltipProvider>
        <Tooltip>
          {/* A wrapper, not the button, triggers the tooltip: the button's name is not read twice. */}
          <TooltipTrigger asChild>
            <span data-slot="saving-to" className={cn('flex min-w-0', className)}>
              <DropdownMenuTrigger asChild>
                {/* The primitive pads a button holding an icon 12px each side (has-[>svg]:px-3): the design's 10 / 8 under the same condition. */}
                <Button
                  variant="outline"
                  className="group/press h-10 max-w-full min-w-0 justify-start gap-2 bg-transparent pr-2 pl-2.5 text-left font-normal has-[>svg]:pr-2 has-[>svg]:pl-2.5"
                  aria-keyshortcuts={shortcut ? ariaShortcut(shortcut) : undefined}
                >
                  <span className="flex min-w-0 flex-col">
                    <span data-slot="saving-to-line" className="truncate text-caption text-muted-foreground group-active/press:text-muted-foreground-strong">
                      Saving to
                    </span>
                    <span data-slot="saving-to-line" className="truncate text-label font-medium text-foreground">
                      {target}
                    </span>
                  </span>
                  <ChevronDown aria-hidden strokeWidth={2.2} className="ml-auto size-3.5 text-muted-foreground" />
                </Button>
              </DropdownMenuTrigger>
            </span>
          </TooltipTrigger>
          {!isOpen && <TooltipContent sideOffset={6}>{target}</TooltipContent>}
        </Tooltip>
      </TooltipProvider>
      <DropdownMenuContent align="start" onKeyDown={onKeyDown} className="min-w-48">
        <DropdownMenuLabel>Profile</DropdownMenuLabel>
        {profilesFailed ? (
          <DropdownMenuItem disabled>Could not load the server's profiles</DropdownMenuItem>
        ) : (
          profiles.length === 0 && <DropdownMenuItem disabled>No profiles on this server</DropdownMenuItem>
        )}
        {profiles.map((p, i) => (
          <DropdownMenuItem key={p.slug} onSelect={() => pick(p.slug)} title={p.description}>
            <span className="truncate">{p.slug}</span>
            {p.slug === defaultProfile && <Badge variant="secondary">default</Badge>}
            {p.slug === active && <Check aria-label="active" className="size-4" />}
            {i < 9 && <DropdownMenuShortcut>{i + 1}</DropdownMenuShortcut>}
          </DropdownMenuItem>
        ))}
        {onMakeDefault && current && current.slug !== defaultProfile && (
          <>
            <DropdownMenuSeparator />
            <DropdownMenuItem onSelect={() => onMakeDefault(current.slug)}>Make default</DropdownMenuItem>
          </>
        )}
      </DropdownMenuContent>
    </DropdownMenu>
  );
}
