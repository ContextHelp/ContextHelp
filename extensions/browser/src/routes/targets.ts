/**
 * Where a view opens: one target per route (DR-4). Paths are the shared
 * route grammar; the sidebar keeps them in memory, a full-tab page in the
 * location hash. A path segment is always one encoded id or slug, so an id
 * such as "../settings" stays an id and never reaches another route.
 */
export type Target =
  | { kind: 'home' }
  | { kind: 'object'; id: string }
  | { kind: 'entity'; slug: string }
  | { kind: 'browse'; q: string }
  | { kind: 'list'; id: string }
  | { kind: 'page' };

export type TargetKind = Target['kind'];

/** The surface's own start view (the sidebar: the capture form). */
export const HOME: Target = { kind: 'home' };

/** Longest id or slug a path carries; longer ones match no route. */
export const MAX_PARAM = 512;

function segment(value: string): string {
  if (value === '' || value.length > MAX_PARAM) throw new Error(`route parameter must be 1-${MAX_PARAM} chars`);
  return encodeURIComponent(value);
}

/** The path of a target, e.g. `/objects/o1` or `/browse?q=...`. */
export function toPath(t: Target): string {
  switch (t.kind) {
    case 'home':
      return '/';
    case 'object':
      return `/objects/${segment(t.id)}`;
    case 'entity':
      return `/entities/${segment(t.slug)}`;
    case 'browse':
      return t.q ? `/browse?q=${encodeURIComponent(t.q)}` : '/browse';
    case 'list':
      return `/lists/${segment(t.id)}`;
    case 'page':
      return '/page';
  }
}

function decode(raw: string): string | null {
  try {
    const v = decodeURIComponent(raw);
    return v === '' || v.length > MAX_PARAM ? null : v;
  } catch {
    return null;
  }
}

/** The target a path names; null when it names no route. */
export function parsePath(path: string): Target | null {
  if (!path.startsWith('/')) return null;
  const [pathname, query = ''] = path.split('?', 2);
  const parts = pathname.split('/').slice(1);
  if (parts.length === 1 && parts[0] === '') return HOME;
  if (parts.length === 1 && parts[0] === 'page') return { kind: 'page' };
  if (parts.length === 1 && parts[0] === 'browse') {
    return { kind: 'browse', q: new URLSearchParams(query).get('q') ?? '' };
  }
  if (parts.length !== 2) return null;
  const value = decode(parts[1]);
  if (value === null) return null;
  switch (parts[0]) {
    case 'objects':
      return { kind: 'object', id: value };
    case 'entities':
      return { kind: 'entity', slug: value };
    case 'lists':
      return { kind: 'list', id: value };
    default:
      return null;
  }
}
