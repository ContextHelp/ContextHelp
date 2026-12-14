/**
 * Stands in for a Playwright worker in harness.spec.ts: starts dpkms the
 * way the fixtures do, prints its pid, port and directory as one JSON line
 * and waits to be killed. Run with node (type stripping).
 */
import { startDpkms } from './dpkms.ts';

const dpkms = await startDpkms();
process.stdout.write(`${JSON.stringify({ pid: dpkms.pid(), port: dpkms.port, dir: dpkms.dir })}\n`);
setInterval(() => {}, 1 << 30);
