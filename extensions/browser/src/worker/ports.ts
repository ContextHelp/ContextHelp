import { describeSender, senderAllowed } from '@exo/messaging';
import type { PortLike, RuntimeLike } from '@exo/messaging';
import type { Unsubscribe } from '@exo/types';
import { EVENT_STREAM_PORT } from '../services/events';
import { PREVIEW_PORT } from '../services/preview';
import { PAGES_ONLY } from './serve';

export { EVENT_STREAM_PORT, PREVIEW_PORT };

/**
 * Accept connections on the port `name` ({@link EVENT_STREAM_PORT},
 * {@link PREVIEW_PORT}) from extension pages only; any other opener is
 * disconnected before anything is posted to it. The worker bus's
 * allowPeers covers only its own exo-events:* ports, so these ports keep
 * their own guard, deciding with Exo's sender classification and policy.
 * Ports of other names are left alone. `runtime` is the worker's runtime:
 * its id and getURL('') pin "this extension".
 */
export function acceptPagePorts(
  runtime: Pick<RuntimeLike, 'id' | 'getURL'> & { onConnect: NonNullable<RuntimeLike['onConnect']> },
  name: string,
  accept: (port: PortLike) => void,
): Unsubscribe {
  const listener = (port: PortLike) => {
    if (port.name !== name) return;
    // No context claim exists at connect time; Exo decides on the sender kind.
    if (!senderAllowed(PAGES_ONLY, describeSender('page', port.sender, runtime))) {
      port.disconnect();
      return;
    }
    accept(port);
  };
  runtime.onConnect.addListener(listener);
  return () => runtime.onConnect.removeListener(listener);
}
