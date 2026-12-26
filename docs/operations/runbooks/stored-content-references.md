# Blob references: upgrade, roll back, check older rows

Content above `storage.blob.threshold` lives in the blob store. Each object
row records the blobs the server stored for it (`objects.blob_keys`, SQLite
migration 094, Postgres 75).

## Upgrade

The migration adds the column and a trigger. It rewrites no row, so its
time does not grow with the store. SQLite takes its usual pre-migration
snapshot first (`storage.migrate_snapshot`).

Rows written before the column have it `NULL`: their blobs are worked out
from the row (reference plus matching `metadata.blob_key`).

## Roll back

The previous binary opens an upgraded store and works on it. It does not
record keys. When it changes an object's content or metadata, the trigger
clears what the row recorded, and after the next upgrade that row is read
like one written before the column. Nothing is lost.

While it runs, it also behaves as it did before the upgrade.

## Check older rows

A row written before the column cannot show who wrote its metadata. This
read-only query lists such rows that name a blob another row also names.
Identical content shares one blob, so matches can be expected; look at
pairs whose content has nothing in common, or whose owners differ.

SQLite (`sqlite3 -readonly <database>`):

```sql
WITH named(id, older, key) AS (
  SELECT id, blob_keys IS NULL, json_extract(metadata, '$.blob_key') FROM objects
  UNION SELECT id, blob_keys IS NULL, json_extract(metadata, '$.original_blob_key') FROM objects
  UNION SELECT id, blob_keys IS NULL, substr(raw_content, 8) FROM objects WHERE raw_content GLOB 'blob://*'
  UNION SELECT id, blob_keys IS NULL, substr(text_content, 8) FROM objects WHERE text_content GLOB 'blob://*'
  UNION SELECT o.id, 0, k.value FROM objects o, json_each(o.blob_keys, '$.k') k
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
)
SELECT DISTINCT a.key AS blob_key, a.id AS older_row, b.id AS other_row
FROM named a JOIN named b ON a.key = b.key AND a.id <> b.id
WHERE a.older AND a.key <> ''
ORDER BY 1, 2, 3;
```

With Postgres column encryption the sealed columns cannot be queried, so
the report misses those rows.
