/**
 * @jest-environment node
 */
import { isNotSupported } from '../data/source';
import type { KnowledgeObject } from '../api/types';
import type { KnowledgeSource } from '../data/source';
import type { ObjectRevision, PatchOptions } from './knowledge';
import {
  NotImplemented,
  apiService,
  captureService,
  isNotImplemented,
  knowledgeService,
  lookupService,
  settingsService,
  type KnowledgeService,
} from './contracts';

describe('service contracts', () => {
  it('binds every service to its own key', () => {
    const keys = [apiService, settingsService, captureService, lookupService, knowledgeService].map((s) => s.key);
    expect(keys).toEqual(['api', 'settings', 'capture', 'lookup', 'knowledge']);
  });

  it('NotImplemented is recognised by name, as it arrives over RPC', () => {
    expect(isNotImplemented(new NotImplemented('capture.request'))).toBe(true);
    expect(isNotImplemented({ name: 'NotImplemented', message: 'x' })).toBe(true);
    expect(isNotImplemented(new Error('x'))).toBe(false);
    expect(isNotImplemented(undefined)).toBe(false);
    expect(isNotSupported(new NotImplemented('x'))).toBe(false);
    expect(new NotImplemented('capture.request').message).toBe('capture.request is not implemented yet');
  });

  it('the knowledge service covers what the data layer reads, with the same signatures', () => {
    // Compile-time: tsc fails here if the two drift apart.
    type Shared = Pick<KnowledgeSource, 'search' | 'entities' | 'jobs'> & {
      objects: Pick<KnowledgeSource['objects'], 'get'>;
    };
    const asSource = (k: KnowledgeService): Shared => k;
    expect(typeof asSource).toBe('function');
  });

  it('one object version type flows from reads and history into ifMatch', async () => {
    // Compile-time: tsc fails here if a version read back cannot be sent as If-Match.
    type Same<A, B> = [A] extends [B] ? ([B] extends [A] ? true : false) : false;
    const fromObject: Same<NonNullable<KnowledgeObject['version']>, NonNullable<PatchOptions['ifMatch']>> = true;
    const fromHistory: Same<ObjectRevision['version'], NonNullable<PatchOptions['ifMatch']>> = true;
    expect([fromObject, fromHistory]).toEqual([true, true]);

    const sent: PatchOptions[] = [];
    const k = {
      objects: {
        get: async (id: string): Promise<KnowledgeObject> => ({ id, type: 't', created_at: '', updated_at: '', version: 3 }),
        history: async () => ({ items: [{ version: 2, changedAt: '', changes: { tags: ['a'] } }] }),
        patch: async (_id: string, _p: object, o?: PatchOptions) => {
          sent.push(o ?? {});
          return { id: 'o', type: 't', created_at: '', updated_at: '' };
        },
      },
    } satisfies { objects: Pick<KnowledgeService['objects'], 'get' | 'history' | 'patch'> };
    const obj = await k.objects.get('o');
    await k.objects.patch('o', {}, { ifMatch: obj.version });
    const [rev] = (await k.objects.history()).items;
    await k.objects.patch('o', {}, { ifMatch: rev.version });
    expect(sent).toEqual([{ ifMatch: 3 }, { ifMatch: 2 }]);
  });
});
