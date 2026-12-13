import { defineModel } from '@exo/storage';
import type { StandardSchemaV1, StorageAdapter } from '@exo/types';

interface Row {
  urlNormalized: string;
}

const anyRow: StandardSchemaV1<Row> = {
  '~standard': { version: 1, vendor: 'test', validate: (value: unknown) => ({ value: value as Row }) },
};

/** The URLs the lookups store holds on disk, read past its API. Test-only. */
export async function lookupsOnDisk(adapter: StorageAdapter): Promise<string[]> {
  const raw = defineModel({ name: 'lookups', schema: anyRow, adapter, key: (e: Row) => e.urlNormalized });
  return (await raw.all()).map((e) => e.urlNormalized).sort();
}
