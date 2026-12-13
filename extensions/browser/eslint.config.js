import tsParser from '@typescript-eslint/parser';

// Lint here guards architecture, not style: the shared UI and data layers
// (src/ui, src/data) and the route components (src/routes) serve every
// extension page, so they never reach into one page's entrypoint code.
// Route components read data only through src/data hooks: no service proxy,
// API client, worker module or fetch (ADR-092 rule 5). src/lint.test.ts runs
// this in the test suite.
export default [
  { ignores: ['.exo/**', 'dist/**', 'node_modules/**'] },
  {
    files: ['**/*.{ts,tsx}'],
    languageOptions: {
      parser: tsParser,
      parserOptions: { ecmaFeatures: { jsx: true } },
    },
  },
  {
    files: ['src/ui/**/*.{ts,tsx}', 'src/data/**/*.{ts,tsx}'],
    rules: {
      'no-restricted-imports': [
        'error',
        {
          patterns: [
            {
              regex: '(^|/)entrypoints(/|$)',
              message:
                'src/ui and src/data are shared by every page; take what a page knows as props or through the DataProvider instead.',
            },
          ],
        },
      ],
    },
  },
  {
    files: ['src/routes/**/*.{ts,tsx}'],
    ignores: ['src/routes/**/*.test.{ts,tsx}'],
    rules: {
      'no-restricted-imports': [
        'error',
        {
          patterns: [
            {
              regex: '(^|/)entrypoints(/|$)',
              message: 'Route components serve every surface; take what a page knows as props.',
            },
            {
              regex: '(^|/)(services|worker)(/|$)|(^|/)api/client$',
              message: 'Route components read data through src/data hooks only, never a service, worker or API client.',
            },
          ],
        },
      ],
      'no-restricted-globals': ['error', { name: 'fetch', message: 'Route components read data through src/data hooks.' }],
    },
  },
];
