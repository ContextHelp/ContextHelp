package integration

import (
	"context"
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/santhosh-tekuri/jsonschema/v6"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"

	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storage/sqlite"
)

var us0422InternalIDRe = regexp.MustCompile(`\b[TL]-\d{4}\b`)

func us0422RepoRoot(t *testing.T) string {
	t.Helper()
	root, err := filepath.Abs(filepath.Join("..", ".."))
	require.NoError(t, err)
	_, err = os.Stat(filepath.Join(root, "go.mod"))
	require.NoError(t, err, "expected go.mod at repo root %s", root)
	return root
}

func us0422ValidateCatalogSchema(t *testing.T, root string) {
	t.Helper()
	schemaFile, err := os.Open(filepath.Join(root, ".github", "catalog.schema.json"))
	require.NoError(t, err)
	defer func() { _ = schemaFile.Close() }()

	schemaDoc, err := jsonschema.UnmarshalJSON(schemaFile)
	require.NoError(t, err)
	compiler := jsonschema.NewCompiler()
	require.NoError(t, compiler.AddResource("catalog.schema.json", schemaDoc))
	schema, err := compiler.Compile("catalog.schema.json")
	require.NoError(t, err)

	catalogPath := filepath.Join(root, "skills", "coach", "catalog.json")
	catalogFile, err := os.Open(catalogPath)
	require.NoError(t, err)
	defer func() { _ = catalogFile.Close() }()

	inst, err := jsonschema.UnmarshalJSON(catalogFile)
	require.NoError(t, err)
	require.NoError(t, schema.Validate(inst))

	_, manifestErr := os.Stat(filepath.Join(root, "skills", "coach", "manifest.json"))
	assert.True(t, os.IsNotExist(manifestErr), "skills/coach must not ship legacy manifest.json")

	rawCatalog, err := os.ReadFile(catalogPath)
	require.NoError(t, err)
	var cat struct {
		Name     string `json:"name"`
		Slug     string `json:"slug"`
		Category string `json:"category"`
		Requires struct {
			Ctxt  bool `json:"ctxt"`
			Dpkms bool `json:"dpkms"`
		} `json:"requires"`
		Provides struct {
			Commands []string `json:"commands"`
		} `json:"provides"`
	}
	require.NoError(t, json.Unmarshal(rawCatalog, &cat))
	assert.Equal(t, "Coach", cat.Name)
	assert.Equal(t, "coach", cat.Slug)
	assert.Equal(t, "skills", cat.Category)
	assert.True(t, cat.Requires.Ctxt)
	assert.True(t, cat.Requires.Dpkms)
	for _, wantCmd := range []string{
		"ctxt collection show",
		"ctxt feed list",
		"ctxt compose faq",
		"ctxt compose brief",
	} {
		assert.Contains(t, cat.Provides.Commands, wantCmd)
	}
}

func us0422ParseSkillFrontmatter(t *testing.T, raw string) map[string]any {
	t.Helper()
	lines := strings.Split(strings.ReplaceAll(raw, "\r\n", "\n"), "\n")
	require.GreaterOrEqual(t, len(lines), 4, "SKILL.md must contain YAML frontmatter")
	require.Equal(t, "---", lines[0], "SKILL.md must start with ---")

	endIdx := -1
	for i := 1; i < len(lines); i++ {
		if lines[i] == "---" {
			endIdx = i
			break
		}
	}
	require.Greater(t, endIdx, 1, "SKILL.md frontmatter must close with ---")

	fmLines := lines[1:endIdx]
	for i, line := range fmLines {
		trimmed := strings.TrimSpace(line)
		if !strings.HasPrefix(trimmed, "description:") {
			continue
		}
		val := strings.TrimSpace(strings.TrimPrefix(trimmed, "description:"))
		assert.NotEmpty(t, val, "frontmatter description must be non-empty on the same line")
		assert.False(t, strings.HasPrefix(val, "|") || strings.HasPrefix(val, ">"),
			"frontmatter description must be single-line, got %q", val)
		if i+1 < len(fmLines) {
			assert.False(t, strings.HasPrefix(fmLines[i+1], " ") || strings.HasPrefix(fmLines[i+1], "\t"),
				"frontmatter description must not wrap onto continuation lines")
		}
	}

	var meta map[string]any
	require.NoError(t, yaml.Unmarshal([]byte(strings.Join(fmLines, "\n")), &meta))
	return meta
}

func us0422AssertZeroCoachTables(ctx context.Context, t *testing.T, driver storage.StorageDriver) {
	t.Helper()
	d, ok := driver.(*sqlite.Driver)
	require.True(t, ok)
	rows, err := d.DB().QueryContext(ctx, "SELECT name FROM sqlite_master WHERE type='table'")
	require.NoError(t, err)
	defer func() { _ = rows.Close() }()

	var tables []string
	for rows.Next() {
		var name string
		require.NoError(t, rows.Scan(&name))
		tables = append(tables, name)
	}
	require.NoError(t, rows.Err())
	require.NotEmpty(t, tables)

	for _, tbl := range tables {
		low := strings.ToLower(tbl)
		for _, bad := range []string{"coach", "protocol", "experiment"} {
			assert.NotContains(t, low, bad, "unexpected custom coach table %q", tbl)
		}
	}
}

func us0422AssertNoBinaryCoachVerbs(t *testing.T, repoRoot string) {
	t.Helper()
	cmdDir := filepath.Join(repoRoot, "cmd", "ctxt", "cmd")
	entries, err := os.ReadDir(cmdDir)
	require.NoError(t, err)

	fset := token.NewFileSet()
	foundAnyCmd := false
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".go") || strings.HasSuffix(entry.Name(), "_test.go") {
			continue
		}
		file, err := parser.ParseFile(fset, filepath.Join(cmdDir, entry.Name()), nil, 0)
		require.NoError(t, err)
		ast.Inspect(file, func(n ast.Node) bool {
			if kv, ok := n.(*ast.KeyValueExpr); ok {
				us0422CheckCmdUseAndGroupKey(t, kv, &foundAnyCmd)
			}
			return true
		})
	}
	assert.True(t, foundAnyCmd, "expected to inspect cobra commands under cmd/ctxt/cmd")
}

func us0422CheckCmdUseAndGroupKey(t *testing.T, kv *ast.KeyValueExpr, foundAnyCmd *bool) {
	t.Helper()
	if id, ok := kv.Key.(*ast.Ident); ok && id.Name == "Use" {
		if lit, ok := kv.Value.(*ast.BasicLit); ok && lit.Kind == token.STRING {
			if use, err := strconv.Unquote(lit.Value); err == nil {
				*foundAnyCmd = true
				if fields := strings.Fields(use); len(fields) > 0 {
					verb := strings.ToLower(fields[0])
					assert.NotEqual(t, "coach", verb, "forbidden ctxt coach command found")
					assert.NotEqual(t, "ask", verb, "forbidden ctxt ask command found")
				}
			}
		}
	}
	if lit, ok := kv.Key.(*ast.BasicLit); ok && lit.Kind == token.STRING {
		if key, err := strconv.Unquote(lit.Value); err == nil {
			if valLit, ok := kv.Value.(*ast.BasicLit); ok && valLit.Kind == token.STRING {
				if val, vErr := strconv.Unquote(valLit.Value); vErr == nil && (val == "compose" || val == "interact" || val == "knowledge") {
					low := strings.ToLower(key)
					assert.NotEqual(t, "coach", low, "forbidden coach command group entry")
					assert.NotEqual(t, "ask", low, "forbidden ask command group entry")
				}
			}
		}
	}
}

func us0422AssertNoDerivedTypesSilo(t *testing.T, repoRoot string) {
	t.Helper()
	err := filepath.WalkDir(filepath.Join(repoRoot, "internal"), func(path string, d os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		assert.NotContains(t, string(raw), "DerivedTypes", "unexpected DerivedTypes silo in %s", path)
		return nil
	})
	require.NoError(t, err)
}
