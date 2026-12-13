import tsParser from '@typescript-eslint/parser';

// Lint here guards architecture, not style: the shared UI and data layers
// (src/ui, src/data) serve every extension page, so they never reach into
// one page's entrypoint code. src/lint.test.ts runs this in the test suite.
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
];
