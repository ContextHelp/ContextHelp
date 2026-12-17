import { OptionsForm } from './OptionsForm';

/** The options page (a tab, or the browser's extension options): the options view, centred. */
export function Options() {
  return (
    <main className="mx-auto flex max-w-lg flex-col gap-4 p-4">
      <OptionsForm />
    </main>
  );
}
