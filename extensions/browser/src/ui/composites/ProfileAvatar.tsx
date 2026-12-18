import { cn } from '../lib/cn';

/** The letter a profile shows: the first of its name, after any `namespace:`. */
export function profileInitial(profile: string): string {
  const name = profile.includes(':') ? profile.slice(profile.lastIndexOf(':') + 1) : profile;
  return (Array.from(name.trim())[0] ?? '').toUpperCase();
}

/**
 * A profile's initial on a small tile, next to its name wherever a profile
 * is named. Neutral and the same for every profile: the surface fill, body
 * ink and the field edge, never the action colour. Decorative: the name
 * beside it is what the reader hears, so the tile is hidden from assistive
 * tech.
 */
export function ProfileAvatar({ profile, className }: { profile: string; className?: string }) {
  return (
    <span
      aria-hidden="true"
      data-slot="profile-avatar"
      className={cn(
        'inline-flex size-5 shrink-0 items-center justify-center rounded-sm border border-input bg-muted text-caption font-bold text-foreground',
        className,
      )}
    >
      {profileInitial(profile)}
    </span>
  );
}
