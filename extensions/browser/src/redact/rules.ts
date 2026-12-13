export interface RedactRule {
  id: string;
  pattern: RegExp;
  replacement: string;
}

/**
 * Port of the server's ambient default redaction rules. Ids, order and
 * replacements are verbatim. Patterns match the Go ones except
 * credit-card, rewritten from the lazy nested form
 * `\b(?:\d[ -]*?){13,16}\b` to a bounded one (13-16 digits, at most one
 * space or dash between digits) that cannot backtrack catastrophically
 * on a backtracking engine.
 */
export const DEFAULT_RULES: readonly RedactRule[] = [
  { id: 'aws-access-key', pattern: /AKIA[0-9A-Z]{16}/g, replacement: '[AWS_ACCESS_KEY_REDACTED]' },
  { id: 'aws-secret-key', pattern: /[A-Za-z0-9/+=]{40}/g, replacement: '[AWS_SECRET_REDACTED]' },
  { id: 'github-pat', pattern: /ghp_[A-Za-z0-9]{36,}/g, replacement: '[GITHUB_PAT_REDACTED]' },
  { id: 'openai-key', pattern: /sk-[A-Za-z0-9]{20,}/g, replacement: '[OPENAI_KEY_REDACTED]' },
  {
    id: 'bearer-token',
    pattern: /[Bb]earer\s+[A-Za-z0-9._\-+/=]{20,}/g,
    replacement: 'Bearer [TOKEN_REDACTED]',
  },
  { id: 'ssn-us', pattern: /\b\d{3}-\d{2}-\d{4}\b/g, replacement: '[SSN_REDACTED]' },
  { id: 'credit-card', pattern: /\b(?:\d[ -]?){12,15}\d\b/g, replacement: '[CC_REDACTED]' },
];
