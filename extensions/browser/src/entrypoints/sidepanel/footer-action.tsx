import { createContext, useContext, type ReactNode } from 'react';
import { createPortal } from 'react-dom';

/**
 * Where a view's primary action goes: the panel footer's end. Undefined
 * outside a panel shell (the action renders in place); null while the
 * footer is not drawn yet or not shown (the action waits).
 */
const FooterSlot = createContext<HTMLElement | null | undefined>(undefined);

export const FooterSlotProvider = FooterSlot.Provider;

/**
 * A view's primary action, drawn at the end of the panel footer beside
 * "Saving to". A submit button out there names its form with the `form`
 * attribute. Outside a panel shell it stays where the view put it.
 */
export function FooterAction({ children }: { children: ReactNode }) {
  const slot = useContext(FooterSlot);
  if (slot === undefined) return <>{children}</>;
  return slot ? createPortal(children, slot) : null;
}
