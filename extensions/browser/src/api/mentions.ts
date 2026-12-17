// dpkms sends a stored object's mentions as URI records ({Scheme,
// Namespace, ID, Query, Fragment, ...}), not strings; requests take
// strings (`@ns.name` or `ctxt://entity/...`). Objects read from the server
// are given their mentions as the URI's canonical string, as the server
// prints it, so every reader sees the `string[]` the types declare.

/** A mention as text: a string as is, a URI record as its canonical string; anything else null. */
export function mentionText(v: unknown): string | null {
  if (typeof v === 'string') return v === '' ? null : v;
  if (typeof v !== 'object' || v === null) return null;
  const { Scheme, Namespace, ID, Query, Fragment } = v as Record<string, unknown>;
  if (![Scheme, Namespace, ID].every((p) => typeof p === 'string' && p !== '')) return null;
  let out = `${Scheme as string}://${Namespace as string}/${ID as string}`;
  if (typeof Query === 'string' && Query !== '') out += `?${Query}`;
  if (typeof Fragment === 'string' && Fragment !== '') out += `#${Fragment}`;
  return out;
}

/** `o` with its mentions as text (see the file comment); unchanged when it has none. */
export function withMentionText<T extends { mentions?: unknown }>(o: T): T {
  if (o === null || typeof o !== 'object' || o.mentions === undefined) return o;
  const list = Array.isArray(o.mentions) ? o.mentions : [];
  return { ...o, mentions: list.map(mentionText).filter((m): m is string => m !== null) } as T;
}
