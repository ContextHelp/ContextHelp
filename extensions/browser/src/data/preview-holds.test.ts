/** @jest-environment node */
/**
 * The side panel's preview holds over its port: the worker is told each
 * hold and release; after the port closed (the worker restarted), the
 * reconnect holds again exactly the tabs still held.
 */
import { PREVIEW_PORT } from '../services/preview';
import { portPair, type FakePortEnd } from '../worker/testing/port-pair';
import { createPreviewHolds } from './preview-holds';

function setup() {
  const timers: Array<() => void> = [];
  const ports: Array<{ name: string; worker: FakePortEnd; got: unknown[] }> = [];
  const holds = createPreviewHolds({
    connect: () => {
      const { page, worker } = portPair(PREVIEW_PORT);
      const got: unknown[] = [];
      worker.onMessage.addListener((m) => got.push(m));
      ports.push({ name: page.name ?? '', worker, got });
      return page;
    },
    setTimer: (fn) => timers.push(fn),
    clearTimer: () => undefined,
  });
  return { holds, ports, timers };
}

it('opens no port before the first hold', () => {
  const s = setup();
  s.holds.release(5);
  expect(s.ports).toHaveLength(0);
});

it('posts each hold and release on the preview port', () => {
  const s = setup();
  s.holds.hold(5);
  s.holds.release(5);
  s.holds.hold(7);
  s.holds.release(7);
  expect(s.ports.map((p) => p.name)).toEqual([PREVIEW_PORT]);
  expect(s.ports[0].got).toEqual([{ hold: 5 }, { release: 5 }, { hold: 7 }, { release: 7 }]);
});

it('a release of a tab not held posts nothing', () => {
  const s = setup();
  s.holds.hold(5);
  s.holds.release(9);
  expect(s.ports[0].got).toEqual([{ hold: 5 }]);
});

it('after the worker closed the port, the reconnect holds the tabs still held, and only those', () => {
  const s = setup();
  s.holds.hold(5);
  s.holds.hold(7);
  s.ports[0].worker.disconnect();
  // While closed: the worker already let go of everything this port held.
  s.holds.release(7);
  s.holds.hold(9);
  expect(s.ports[0].got).toEqual([{ hold: 5 }, { hold: 7 }]);
  s.timers.shift()!();
  expect(s.ports).toHaveLength(2);
  expect(s.ports[1].got).toEqual([{ hold: 5 }, { hold: 9 }]);
  s.holds.release(5);
  expect(s.ports[1].got).toEqual([{ hold: 5 }, { hold: 9 }, { release: 5 }]);
});
