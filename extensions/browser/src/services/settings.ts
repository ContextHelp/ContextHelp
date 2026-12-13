import { defineService } from '@exo/messaging';
import type { SettingsService } from '../worker/settings';

/** Settings without the token, served by the worker to extension pages. */
export const settingsService = defineService<SettingsService>('settings');
