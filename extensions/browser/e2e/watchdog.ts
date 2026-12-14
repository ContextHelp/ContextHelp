/**
 * Ends a dpkms the harness started once nobody can stop it any more.
 *
 *   node watchdog.ts <parent-pid> <pgid> <deadline-epoch-ms> <grace-ms>
 *
 * Spawned detached by the harness next to each dpkms (dpkms.ts,
 * startWatchdog). Every 250 ms: if process group <pgid> is gone, exit;
 * if this process's parent is no longer <parent-pid> (the worker died,
 * even by SIGKILL, and this process was reparented) or the deadline
 * passed, signal the group TERM, then KILL if it outlasts the grace
 * period. Reading the parent pid rather than probing <parent-pid> is immune
 * to pid reuse. Works the same on macOS and Linux.
 */
export {}; // a module, not a global script

const [parentPid, pgid, deadline, grace] = process.argv.slice(2).map(Number);

function signal(sig: NodeJS.Signals | 0): boolean {
  try {
    process.kill(-pgid, sig);
    return true;
  } catch (err) {
    return (err as NodeJS.ErrnoException).code === 'EPERM';
  }
}

let killAt = 0; // set once TERM is sent

setInterval(() => {
  if (!signal(0)) process.exit(0);
  if (killAt) {
    if (Date.now() < killAt) return;
    signal('SIGKILL');
    process.exit(0);
  }
  if (process.ppid === parentPid && Date.now() < deadline) return;
  signal('SIGTERM');
  killAt = Date.now() + grace;
}, 250);
