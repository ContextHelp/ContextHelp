import { defineConfig } from '@exo/cli';

export default defineConfig({
  name: 'ctxt-browser',
  description: 'Capture the current page into your ctxt knowledge base.',
  // The popup reads the active tab it was opened on.
  permissions: ['activeTab'],

  justifications: {
    tabs: 'the popup reads the title and URL of the active tab to capture it',
  },

  // Loopback default server; any other server is requested at runtime from
  // the options page (match patterns ignore the port).
  hostPermissions: ['http://127.0.0.1/*'],
  optionalHostPermissions: ['https://*/*', 'http://*/*'],

  // Build both browsers with one `exo build` (`exo build firefox` builds one).
  browsers: ['chrome', 'firefox'],
});
