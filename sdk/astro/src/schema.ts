import { z } from "astro/zod";

/** What the loader stores for one dpkms object (entries are keyed by object id). */
export const ctxtObjectSchema = z.object({
  id: z.string(),
  /** Object type, e.g. "knowledge". */
  type: z.string(),
  /** Object subtype, e.g. "brief", "link", "note". */
  subtype: z.string().optional(),
  /** metadata.title, else the first non-empty content line, else the id. */
  title: z.string(),
  /** The raw content; the whole body even when the list response previewed it. */
  content: z.string(),
  /** The derived plain text, when the instance has it. */
  textContent: z.string().optional(),
  /** True only when the whole body could not be fetched and content is a preview. */
  contentTruncated: z.boolean(),
  tags: z.array(z.string()),
  summaries: z.array(z.string()),
  /** Object metadata, minus the transport flags (content_truncated, blob_key). */
  metadata: z.record(z.unknown()),
  status: z.string().optional(),
  createdAt: z.coerce.date(),
  updatedAt: z.coerce.date(),
  source: z.string().optional(),
  provenance: z.object({
    sourceKey: z.string().optional(),
    pipeline: z.string().optional(),
    contentHash: z.string().optional(),
    registryInfluences: z.array(z.string()),
  }),
});

export type CtxtObject = z.infer<typeof ctxtObjectSchema>;

/**
 * The wire object, as far as the loader reads it. Lenient: a topic's
 * field projection may drop any field but the id and type; unknown
 * fields are ignored.
 */
export const wireObjectSchema = z
  .object({
    id: z.string(),
    type: z.string(),
    subtype: z.string().optional(),
    raw_content: z.string().optional().default(""),
    text_content: z.string().optional(),
    metadata: z.record(z.unknown()).nullish(),
    summaries: z.array(z.string()).nullish(),
    tags: z.array(z.object({ label: z.string() }).passthrough()).nullish(),
    source: z.string().optional(),
    source_key: z.string().optional(),
    pipeline: z.string().optional(),
    content_hash: z.string().optional(),
    registry_influences: z.array(z.string()).nullish(),
    status: z.string().optional(),
    created_at: z.string().optional(),
    updated_at: z.string().optional(),
  })
  .passthrough();

export type WireObject = z.infer<typeof wireObjectSchema>;

export const listResponseSchema = z.object({
  data: z.array(wireObjectSchema),
  next_changed_after: z.number().int().nonnegative(),
});
