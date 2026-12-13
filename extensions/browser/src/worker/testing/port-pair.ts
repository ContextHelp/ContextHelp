/**
 * Two connected fake ports, as `runtime.connect` gives a page and
 * `onConnect` the worker: a message posted on one end arrives on the
 * other (structured-cloned, synchronously); disconnect() on one end fires
 * onDisconnect on the other only. Test-only.
 */
import type { PlatformSenderLike, PortLike } from '@exo/messaging';
import { Event } from './fake-chrome';

export interface FakePortEnd extends PortLike {
  readonly onMessage: Event<(message: unknown) => void>;
  readonly onDisconnect: Event<(port?: PortLike) => void>;
  /** Messages posted on this end. */
  readonly posted: unknown[];
  /** True once either end disconnected. */
  readonly closed: boolean;
}

export function portPair(name: string, sender: PlatformSenderLike = {}): { page: FakePortEnd; worker: FakePortEnd } {
  let closed = false;
  const end = (s?: PlatformSenderLike) => {
    const e = {
      name,
      sender: s,
      posted: [] as unknown[],
      onMessage: new Event<(message: unknown) => void>(),
      onDisconnect: new Event<(port?: PortLike) => void>(),
      get closed() {
        return closed;
      },
    };
    return e;
  };
  const page = end();
  const worker = end(sender);
  const wire = (from: typeof page, to: typeof page) =>
    Object.assign(from, {
      postMessage(m: unknown) {
        if (closed) throw new Error('Attempting to use a disconnected port object');
        from.posted.push(m);
        to.onMessage.fire(JSON.parse(JSON.stringify(m)) as unknown);
      },
      disconnect() {
        if (closed) return;
        closed = true;
        to.onDisconnect.fire(to as unknown as PortLike);
      },
    });
  return { page: wire(page, worker) as FakePortEnd, worker: wire(worker, page) as FakePortEnd };
}
