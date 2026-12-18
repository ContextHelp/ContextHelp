import { createContext, useContext } from 'react';

/**
 * Shows settings in the panel, in place of the current view (the header's
 * gear does the same). Null outside a panel that can.
 */
export const OpenOptionsContext = createContext<(() => void) | null>(null);

export const useOpenOptions = () => useContext(OpenOptionsContext);
