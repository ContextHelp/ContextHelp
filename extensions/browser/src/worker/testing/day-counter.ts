/**
 * The capture day counter as after install seeding, for worker tests that
 * count captures but do not test the counter itself. Test-only.
 */
import { createDayCounter, type DayCounter, type DayCounterOptions } from '../../models/day-counter';

export function seededCaptureCounter(o: Omit<DayCounterOptions, 'key'>): DayCounter {
  const c = createDayCounter({ key: 'captures', ...o });
  // Every later call queues behind the seeding on the counter's chain.
  void c.seed();
  return c;
}
