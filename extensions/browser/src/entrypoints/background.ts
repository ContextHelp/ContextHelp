import { defineBackground } from '@exo/cli';
import { registerCommands } from '../commands';

// Service worker. Context menus, the side panel behaviour, the HTTP client
// and the capture jobs land here.
export default defineBackground(() => {
  registerCommands();
});
