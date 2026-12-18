import { Settings } from './Settings';

/** The options page (a tab, or the browser's extension options): settings, centred. */
export function Options() {
  return (
    <main className="mx-auto flex max-w-lg flex-col">
      <Settings />
    </main>
  );
}
