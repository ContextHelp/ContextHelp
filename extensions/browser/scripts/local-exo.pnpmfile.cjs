// Dev-only pnpm hook: resolves every @exo/* dependency from a local exo
// checkout instead of the registry. Used by scripts/link-exo.sh; never loaded
// by a plain `pnpm install`.
const path = require('node:path');

const root = process.env.EXO_LOCAL;

function readPackage(pkg) {
  if (!root) return pkg;
  for (const field of ['dependencies', 'devDependencies']) {
    for (const name of Object.keys(pkg[field] ?? {})) {
      if (name.startsWith('@exo/')) {
        // @exo/e2e is copied, not linked: a link resolves its
        // @playwright/test peer from the exo checkout, loading a second
        // Playwright with a different browser revision.
        const protocol = name === '@exo/e2e' ? 'file' : 'link';
        pkg[field][name] = `${protocol}:${path.join(root, 'packages', name.slice(5))}`;
      }
    }
  }
  return pkg;
}

module.exports = { hooks: { readPackage } };
