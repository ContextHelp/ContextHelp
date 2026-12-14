/**
 * @jest-environment node
 */
import { refusesHosted } from './hosted';

describe('refusesHosted', () => {
  it.each(['http://localhost:8080', 'http://127.0.0.1:9', 'https://ctxt.example.test', ''])(
    'refuses hosted backends for %p: no server is opted in to hosted yet',
    (serverUrl) => {
      expect(refusesHosted({ serverUrl })).toBe(true);
    },
  );
});
