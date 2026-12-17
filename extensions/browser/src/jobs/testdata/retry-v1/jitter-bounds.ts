/**
 * The `jitter_bounds` vectors of kit's retry-v1 contract, copied unchanged
 * from hop.top/kit v0.5.0-beta.23, contracts/retry-v1/backoff.json (MIT,
 * see LICENSE in this directory). With jitter on, every delay lies in
 * [0, max_ns], both ends reachable; max_ns is the unjittered delay
 * min(base * 2^attempt, max). Durations are integer nanoseconds; attempt is
 * 0-indexed; an absent base_ns is 100ms and an absent max_ns 30s.
 */
export const DEFAULT_BASE_NS = 100_000_000;
export const DEFAULT_MAX_NS = 30_000_000_000;

export interface JitterBoundsVector {
  name: string;
  config: { base_ns?: number; max_ns?: number };
  attempt: number;
  max_ns: number;
}

export const JITTER_BOUNDS: readonly JitterBoundsVector[] = [
  { name: 'default config attempt 0', config: {}, attempt: 0, max_ns: 100000000 },
  { name: 'default config attempt 5', config: {}, attempt: 5, max_ns: 3200000000 },
  { name: 'default config capped', config: {}, attempt: 100, max_ns: 30000000000 },
  { name: 'tiny delay', config: { base_ns: 1, max_ns: 1000 }, attempt: 0, max_ns: 1 },
];
