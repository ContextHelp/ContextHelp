import { describeSender, senderAllowed } from '@exo/messaging';
import type { PortLike, RuntimeLike } from '@exo/messaging';
import type { Unsubscribe } from '@exo/types';
import { EVENT_STREAM_PORT } from '../services/events';
import { PAGES_ONLY } from './serve';

export { EVENT_STREAM_PORT };

/**
 * Accept {@link EVENT_STREAM_PORT} connections from extension pages only;
 * any other opener is disconnected before anything is posted to it. The
 * worker bus's allowPeers covers only its own exo-events:* ports, so this
 * port keeps its own guard, deciding with Exo's sender classification and
 * policy. Ports of other names are left alone. `runtime` is the worker's
 * runtime: its id and getURL('') pin "this extension".
 */
export function acceptPagePorts(
  runtime: Pick<RuntimeLike, 'id' | 'getURL'> & { onConnect: NonNullable<RuntimeLike['onConnect']> },
  accept: (port: PortLike) => void,
): Unsubscribe {
  const listener = (port: PortLike) => {
    if (port.name !== EVENT_STREAM_PORT) return;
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
