import type { CtxtObject, WireObject } from "./schema.ts";

const TRANSPORT_META = new Set(["content_truncated", "blob_key"]);

export function toData(o: WireObject, truncated: boolean): CtxtObject {
  const meta: Record<string, unknown> = {};
  for (const [k, v] of Object.entries(o.metadata ?? {})) if (!TRANSPORT_META.has(k)) meta[k] = v;
  const content = o.raw_content;
  const now = new Date(0);
  const data: CtxtObject = {
    id: o.id,
    type: o.type,
    title: titleOf(o, content),
    content,
    contentTruncated: truncated,
    tags: (o.tags ?? []).map((t) => t.label),
    summaries: o.summaries ?? [],
    metadata: meta,
    createdAt: o.created_at ? new Date(o.created_at) : now,
    updatedAt: o.updated_at ? new Date(o.updated_at) : now,
    provenance: { registryInfluences: o.registry_influences ?? [] },
  };
  if (o.subtype) data.subtype = o.subtype;
  if (o.text_content !== undefined) data.textContent = o.text_content;
  if (o.status) data.status = o.status;
  if (o.source) data.source = o.source;
  if (o.source_key) data.provenance.sourceKey = o.source_key;
  if (o.pipeline) data.provenance.pipeline = o.pipeline;
  if (o.content_hash) data.provenance.contentHash = o.content_hash;
  return data;
}

function titleOf(o: WireObject, content: string): string {
  const t = o.metadata?.["title"];
  if (typeof t === "string" && t.trim() !== "") return t.trim();
  const line = content.split("\n").map((l) => l.trim()).find((l) => l !== "");
  return line ? line.slice(0, 200) : o.id;
}

export function isTruncated(o: WireObject): boolean {
  return o.metadata?.["content_truncated"] === true;
}
