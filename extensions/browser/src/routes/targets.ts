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
  | { kind: 'page' }
  | { kind: 'recent' };

export type TargetKind = Target['kind'];

/** The surface's own start view (the sidebar: the capture form). */
export const HOME: Target = { kind: 'home' };

/** Longest id, slug or browse query a path carries; longer ones match no route. */
export const MAX_PARAM = 512;

/** Prefix of an entity mention URI; the rest is the entity slug. */
export const ENTITY_URI = 'ctxt://entity/';

/** The slug of an entity mention (`ctxt://entity/<slug>`, or `@slug`); null for anything else. */
export function mentionSlug(mention: string): string | null {
  const slug = mention.startsWith(ENTITY_URI) ? mention.slice(ENTITY_URI.length) : mention.startsWith('@') ? mention.slice(1) : '';
  return slug && slug.length <= MAX_PARAM ? slug : null;
}

/**
 * A target or opening that names no route. `kind` survives extension
 * messaging; the message never carries the value.
 */
export class InvalidRoute extends Error {
  readonly kind = 'invalid-route' as const;
  constructor(message: string) {
    super(message);
    this.name = 'InvalidRoute';
  }
}

/** A string param of at most MAX_PARAM chars (`min` 0 lets it be empty); anything else is refused, not coerced. */
function param(value: unknown, min: 0 | 1): string {
  if (typeof value !== 'string' || value.length < min || value.length > MAX_PARAM) {
    throw new InvalidRoute(`route parameter must be a ${min}-${MAX_PARAM} char string`);
  }
  return value;
}

function segment(value: unknown): string {
  return encodeURIComponent(param(value, 1));
}

/** The path of a target, e.g. `/objects/o1` or `/browse?q=...`. Throws `InvalidRoute`. */
export function toPath(t: Target): string {
  if (typeof t !== 'object' || t === null) throw new InvalidRoute('route target must be an object');
  switch (t.kind) {
    case 'home':
      return '/';
    case 'object':
      return `/objects/${segment(t.id)}`;
    case 'entity':
      return `/entities/${segment(t.slug)}`;
    case 'browse': {
      const q = param(t.q, 0);
      return q ? `/browse?q=${encodeURIComponent(q)}` : '/browse';
    }
    case 'list':
      return `/lists/${segment(t.id)}`;
    case 'page':
      return '/page';
    case 'recent':
      return '/recent';
    default:
      throw new InvalidRoute('unknown route kind');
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
  if (parts.length === 1 && parts[0] === 'recent') return { kind: 'recent' };
  if (parts.length === 1 && parts[0] === 'browse') {
    const q = new URLSearchParams(query).get('q') ?? '';
    return q.length > MAX_PARAM ? null : { kind: 'browse', q };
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
