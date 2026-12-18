import { createContext, useContext } from 'react';
import type { SettingsPageName } from '../options/Settings';

/**
 * Shows settings in the panel, in place of the current view (the header's
 * gear does the same), on their root or on `page`. Null outside a panel
 * that can.
 */
export const OpenOptionsContext = createContext<((page?: SettingsPageName) => void) | null>(null);

export const useOpenOptions = () => useContext(OpenOptionsContext);
