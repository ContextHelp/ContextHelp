/**
 * @jest-environment node
 */
import type { KnowledgeService } from '../services/knowledge';
import { createRpcSource } from './rpc-source';

function knowledge(calls: string[]): KnowledgeService {
  const rec = <T>(name: string, value: T) => (...args: unknown[]) => {
    calls.push(`${name} ${JSON.stringify(args)}`);
    return Promise.resolve(value);
  };
  return {
    search: rec('search', { items: [] }),
    objects: { get: rec('objects.get', { id: 'o1' }), patch: rec('patch', {}), history: rec('history', { items: [] }) },
    entities: { get: rec('entities.get', { slug: 's' }), backlinks: rec('backlinks', { items: [] }) },
    lists: { get: rec('lists.get', { id: 'l', title: 't', items: [] }) },
    jobs: { list: rec('jobs.list', { items: [] }) },
  } as unknown as KnowledgeService;
}

describe('worker RPC knowledge source', () => {
  it('reads knowledge through the worker knowledge service only', async () => {
    const calls: string[] = [];
    const s = createRpcSource({ knowledge: knowledge(calls), profiles: async () => [] });
    await s.search('q', { profile: 'work', limit: 20, cursor: 'c' });
    await s.objects.get('o1');
    await s.entities.get('people.ada');
    await s.entities.backlinks('people.ada', { cursor: 'c2' });
    await s.lists.get('l1', {});
    await s.jobs.list({});
    expect(calls).toEqual([
      'search ["q",{"profile":"work","limit":20,"cursor":"c"}]',
      'objects.get ["o1"]',
      'entities.get ["people.ada"]',
      'backlinks ["people.ada",{"cursor":"c2"}]',
      'lists.get ["l1",{}]',
      'jobs.list [{}]',
    ]);
  });

  it('has no this-page read until the worker serves one, so pages hide it', () => {
    expect(createRpcSource({ knowledge: knowledge([]), profiles: async () => [] }).thisPage).toBeUndefined();
  });

  it('starts with no active profile and refuses to switch until the session store exists', async () => {
    const s = createRpcSource({ knowledge: knowledge([]), profiles: async () => [] });
    await expect(s.session.get()).resolves.toEqual({ activeProfile: null });
    await expect(s.session.setActiveProfile('work')).rejects.toMatchObject({ name: 'NotImplemented' });
    await expect(s.captures.list()).rejects.toMatchObject({ name: 'NotImplemented' });
  });
});
