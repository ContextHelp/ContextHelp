# Shared extension packages

Code browser extensions share. Each package holds no product's
words, look or server contract; those stay in the extension. They are MIT, not
AGPL like the rest of this repo, so any extension can use them; see each
package's `LICENSE` and `NOTICE`.

| Package | What it does |
|---|---|
| [`redact`](redact) | Take keys, tokens, card numbers, passwords and personal data out of text |

They are TypeScript source, not published: an extension links them
(`"@ideacrafters/redact": "link:../packages/redact"`) and its bundler compiles
them. They have no dependencies and no install of their own; their tests run
with `extensions/browser`'s.
