import type { StandardSchemaV1 } from '@exo/types';

// Standard Schema validators without a schema library: a stored record or
// value is checked by a plain function, and a failure names what is wrong
// by field only, never with the stored value.

type Check = (v: Record<string, unknown>) => string[];

/** An object schema: `check` lists the invalid fields (empty: valid). */
export function objectSchema<T>(check: Check): StandardSchemaV1<T> {
  return {
    '~standard': {
      version: 1,
      vendor: 'ctxt',
      validate(value) {
        if (typeof value !== 'object' || value === null) return { issues: [{ message: 'not an object' }] };
        const issues = check(value as Record<string, unknown>);
        return issues.length
          ? { issues: issues.map((path) => ({ message: `invalid ${path}`, path: [path] })) }
          : { value: value as T };
      },
    },
  };
}

/** A value schema: `ok` decides; the issue says only that the value is invalid. */
export function valueSchema<T>(ok: (v: unknown) => boolean): StandardSchemaV1<unknown, T> {
  return {
    '~standard': {
      version: 1,
      vendor: 'ctxt',
      validate(value) {
        return ok(value) ? { value: value as T } : { issues: [{ message: 'invalid value' }] };
      },
    },
  };
}
