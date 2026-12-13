import type { Stance } from '../stance';
import type { StanceCounts } from './StanceBar';

/** What a row needs to show a knowledge object; pages map their data onto it. */
export interface ObjectSummary {
  id: string;
  title: string;
  type: string;
  /** RFC 3339; shown as a date. */
  date?: string;
  source?: string;
  tags?: string[];
  /** The caller's own stance on the object. */
  stance?: Stance | null;
  /** Stance spread over captures of the object; shown as a bar. */
  stanceCounts?: StanceCounts;
  /** Why the object is listed (related: "same source", "shares @x"). */
  reason?: string;
}
