// Writes src/env/build.generated.ts for the current CTXT_ENV (default
// development), for typecheck and tests outside an exo command.
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { parseEnvName, resolveEnv } from '../src/env/definitions.ts';
import { writeBuildInfo } from '../src/env/generate.ts';

const root = path.join(path.dirname(fileURLToPath(import.meta.url)), '..');
writeBuildInfo(root, resolveEnv(parseEnvName(process.env.CTXT_ENV), process.env));
