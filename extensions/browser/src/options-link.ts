/**
 * A settings link's click handler. `open` is Exo's openOptions, passed by
 * the entrypoint (app code stays free of CLI imports): the options page in
 * a tab on every browser, where the runtime options call alone can land on
 * the extension details page and still resolve. A failure is logged.
 */
export function settingsLink(open: () => Promise<void>): () => void {
  return () => {
    open().catch((err: unknown) => console.error('options: open:', err instanceof Error ? err.message : String(err)));
  };
}
