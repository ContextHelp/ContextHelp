/**
 * @jest-environment node
 */
import { isNotSupported } from '../data/source';
import type { KnowledgeSource } from '../data/source';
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
});
