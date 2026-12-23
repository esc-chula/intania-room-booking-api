package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestReadCatalogPreservesValues(t *testing.T) {
	path := filepath.Join(t.TempDir(), "projects.json")
	if err := os.WriteFile(path, []byte(`[{"code":"0042","name":"ค่าย \"ลานเกียร์\""}]`), 0o600); err != nil {
		t.Fatal(err)
	}
	catalog, err := readCatalog(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(catalog) != 1 || catalog[0].Code != "0042" || catalog[0].Name != `ค่าย "ลานเกียร์"` {
		t.Fatalf("unexpected catalog: %+v", catalog)
	}
}

func TestRunRejectsInvalidCatalogBeforeDatabaseAccess(t *testing.T) {
	t.Setenv("DATABASE_URL", "")
	for _, tc := range []struct {
		name, data, want string
	}{
		{"malformed", `[{"code":"1001"`, "decode project catalog"},
		{"unknown field", `[{"code":"1001","name":"Project","active":true}]`, `unknown field "active"`},
		{"trailing JSON", `[{"code":"1001","name":"Project"}] []`, "one JSON array"},
		{"empty array", `[]`, "catalog is empty"},
		{"null catalog", `null`, "catalog is empty"},
		{"blank code", `[{"code":" ","name":"Project"}]`, "nonblank code and name"},
		{"blank name", `[{"code":"1001","name":"\t"}]`, "nonblank code and name"},
		{"duplicate code", `[{"code":"1001","name":"A"},{"code":"1001","name":"B"}]`, `duplicate project code "1001"`},
		{"numeric code", `[{"code":1001,"name":"Project"}]`, "cannot unmarshal number"},
		{"invalid UTF-8", "[{\"code\":\"1001\",\"name\":\"\xff\"}]", "must be UTF-8"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "projects.json")
			if err := os.WriteFile(path, []byte(tc.data), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := run(t.Context(), path); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("run error = %v; want %q", err, tc.want)
			}
		})
	}
}
