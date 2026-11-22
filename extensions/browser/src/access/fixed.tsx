// Production: the server origin is a required host permission, granted at
// install. No runtime request exists.
export function AccessState(_props: { pattern: string }) {
  return <>Access to this server is granted when the extension is installed.</>;
}

export function ensureAccess(_pattern: string): Promise<boolean> {
  return Promise.resolve(true);
}
