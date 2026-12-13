import { defineBackground } from '@exo/cli';
import { registerCommands } from '../commands';
import { registerPanelBehavior } from '../panel';

// Service worker. Context menus, the HTTP client and the capture jobs land
// here.
export default defineBackground(() => {
  registerPanelBehavior();
  registerCommands();

  // Runtime content-script registration (registerForGrantedOrigins) goes
  // here. It must leave out the configured server origin: `<all_urls>`
  // covers both captured sites and the server, so "granted" alone would
  // inject the capture script into the server's own pages. Exclude the
  // server origin (or keep a separate list of capture-granted origins) and
  // test it.
});
