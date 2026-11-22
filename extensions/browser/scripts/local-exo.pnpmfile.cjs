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
        pkg[field][name] = `link:${path.join(root, 'packages', name.slice(5))}`;
      }
    }
  }
  return pkg;
}

module.exports = { hooks: { readPackage } };
