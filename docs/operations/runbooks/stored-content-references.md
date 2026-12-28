# Blob references: upgrade, roll back, check older rows

Content above `storage.blob.threshold` lives in the blob store. Each object
row records the blobs the server stored for it (`objects.blob_keys`, SQLite
migration 094, Postgres 75).

## Upgrade

The migration adds the column and a trigger. It rewrites no row, so its
time does not grow with the store. SQLite takes its usual pre-migration
snapshot first (`storage.migrate_snapshot`).

Rows written before the column have it `NULL`: their blobs are worked out
from the row, in the shapes a server wrote: a reference with the matching
`metadata.blob_key`, a captured original named by its artifact node, a
sealed capture's `metadata.blob_key`, or what an expiry redaction left.

## Roll back

The previous binary opens an upgraded store and works on it. It does not
record keys. When it changes an object's content or metadata, the trigger
clears what the row recorded, and after the next upgrade that row is read
like one written before the column.

**Do not run the previous binary's `dpkms housekeeping` after a rollback:**
its blob sweep deletes the originals of objects whose metadata an expiry
redacted.

While it runs, it also behaves as it did before the upgrade:

- texts above the threshold from one source that differ only in case or
  whitespace share one blob, which holds the one stored last;
- an expiry redaction keeps the blob of the content as it was;
- with Postgres column encryption it does not see what sealed rows refer
  to: deleting or updating one object can delete content that a sealed row
  still holds.

## Originals deleted by a selective expiry

Selective expiry is switched off: no new one can be set, and objects that have
one are left whole and counted in a warning on every sweep (`expiry sweep:
expired objects left in place`, `partial`). Set their expiry again without a
scope to erase them, or clear it. What follows applies to sweeps of the
2026-12-26 release.

A scoped expiry that changes an object's content or a summary deletes the
object's original file, once no other object holds it
([ADR-076](../../decisions/ADR-076-media-text-representations.md)). There is
no way back short of restoring a backup taken before the sweep.

- The audit entry `object.expiry_redacted` carries `originals_deleted`: the
  originals removed from the object. The file itself stays while another object
  holds it, or when deleting it failed.
- A file that could not be deleted is logged (`expiry: replaced blob left for
  the sweep`). On SQLite the next `dpkms housekeeping run` removes it. Postgres
  has no blob sweep: the file stays in the blob store.
- Objects redacted by an earlier release keep their originals, and setting the
  same scope again finds nothing left to redact. To remove such a file, delete
  the object. These queries list redacted objects that still keep one; a scope
  of only the note or the metadata (`expiry_redacted_scope`) keeps it by
  design.

SQLite:

```sql
SELECT id, json_extract(metadata, '$.expiry_redacted_scope') AS scope
FROM objects o
WHERE json_extract(metadata, '$.expiry_redacted_at') IS NOT NULL
  AND EXISTS (SELECT 1 FROM json_each(NULLIF(o.graph_json, ''), '$.nodes') n
    WHERE json_extract(n.value, '$.id') = o.id || '/artifact/0'
      AND json_extract(n.value, '$.metadata.blob_key') IS NOT NULL);
```

Postgres:

```sql
SELECT id, metadata->>'expiry_redacted_scope' AS scope
FROM objects o
WHERE metadata->>'expiry_redacted_at' IS NOT NULL
  AND EXISTS (SELECT 1 FROM jsonb_array_elements(CASE WHEN jsonb_typeof(o.graph_json->'nodes') = 'array'
      THEN o.graph_json->'nodes' ELSE '[]'::jsonb END) AS n
    WHERE n->>'id' = o.id || '/artifact/0' AND n->'metadata'->>'blob_key' IS NOT NULL);
```

With Postgres column encryption the sealed columns cannot be queried, so this
misses those rows.

## Check older rows

A row written before the column cannot show who wrote its metadata. This
read-only query lists such rows that name a blob another row also names.
Matches can be expected: identical content shares one blob. Text stored by
an earlier release also shares one when it differs only in case or
whitespace and comes from the same source, and the blob then holds only the
version stored last. Check each pair: the content each row reads, and who
owns it.

Run it right after the first start of the upgraded binary, before any
write: a row written since records its blobs and no longer counts as older.

SQLite (`sqlite3 -readonly <database>`):

```sql
WITH named(id, older, key) AS (
  SELECT id, blob_keys IS NULL, json_extract(metadata, '$.blob_key') FROM objects
  UNION SELECT id, blob_keys IS NULL, json_extract(metadata, '$.original_blob_key') FROM objects
  UNION SELECT id, blob_keys IS NULL, substr(raw_content, 8) FROM objects WHERE raw_content GLOB 'blob://*'
  UNION SELECT id, blob_keys IS NULL, substr(text_content, 8) FROM objects WHERE text_content GLOB 'blob://*'
  UNION SELECT o.id, 0, k.value FROM objects o, json_each(o.blob_keys, '$.k') k
  UNION SELECT o.id, o.blob_keys IS NULL, json_extract(n.value, '$.metadata.blob_key')
    FROM objects o, json_each(NULLIF(o.graph_json, ''), '$.nodes') n
    WHERE json_extract(n.value, '$.node_type') = 'artifact'
)
SELECT DISTINCT a.key AS blob_key, a.id AS older_row, b.id AS other_row
FROM named a JOIN named b ON a.key = b.key AND a.id <> b.id
WHERE a.older AND a.key <> ''
ORDER BY 1, 2, 3;
```

Postgres (run inside `BEGIN READ ONLY; … ROLLBACK;`):

```sql
WITH named(id, older, key) AS (
  SELECT id, blob_keys IS NULL, metadata->>'blob_key' FROM objects
  UNION SELECT id, blob_keys IS NULL, metadata->>'original_blob_key' FROM objects
  UNION SELECT id, blob_keys IS NULL, substr(raw_content, 8) FROM objects WHERE raw_content LIKE 'blob://%'
  UNION SELECT id, blob_keys IS NULL, substr(text_content, 8) FROM objects WHERE text_content LIKE 'blob://%'
  UNION SELECT o.id, FALSE, k FROM objects o, jsonb_array_elements_text(o.blob_keys->'k') AS k
  UNION SELECT o.id, o.blob_keys IS NULL, n->'metadata'->>'blob_key'
    FROM objects o, jsonb_array_elements(CASE WHEN jsonb_typeof(o.graph_json->'nodes') = 'array'
      THEN o.graph_json->'nodes' ELSE '[]'::jsonb END) AS n
    WHERE n->>'node_type' = 'artifact'
)
SELECT DISTINCT a.key AS blob_key, a.id AS older_row, b.id AS other_row
FROM named a JOIN named b ON a.key = b.key AND a.id <> b.id
WHERE a.older AND a.key <> ''
ORDER BY 1, 2, 3;
```

Before the upgrade, when there is no `blob_keys` column yet, this lists the
blobs more than one row reads as its content (SQLite):

```sql
SELECT raw_content, count(*) FROM objects
WHERE raw_content GLOB 'blob://*' GROUP BY 1 HAVING count(*) > 1;
```

and on Postgres:

```sql
SELECT raw_content, count(*) FROM objects
WHERE raw_content LIKE 'blob://%' GROUP BY 1 HAVING count(*) > 1;
```

With Postgres column encryption the sealed columns cannot be queried, so
the report misses those rows. The server opens them when it counts a
blob's references; while one of them cannot be opened (key provider down or
missing), no blob is deleted.
