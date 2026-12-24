# Shared extension packages

Code browser extensions share. Each package holds no product's
words, look or server contract; those stay in the extension.

| Package | What it does |
|---|---|
| [`page-tools`](page-tools) | Work on a web page: pick an element, name it with a selector and find it again, draw on top of the page without styles or events leaking |
| [`redact`](redact) | Take keys, tokens, card numbers, passwords and personal data out of text |

They are TypeScript source, not published: an extension links them
(`"@ideacrafters/redact": "link:../packages/redact"`) and its bundler compiles
them. They have no dependencies and no install of their own; their tests run
with `extensions/browser`'s.
