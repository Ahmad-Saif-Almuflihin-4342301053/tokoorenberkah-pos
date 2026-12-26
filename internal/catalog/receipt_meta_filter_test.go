package catalog

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCatalogReceiptMetaQueriesFilterPrimaryRole(t *testing.T) {
	sqlPath := filepath.Join("..", "db", "queries", "catalog.sql")
	raw, err := os.ReadFile(sqlPath)
	if err != nil {
		t.Fatalf("read catalog.sql: %v", err)
	}
	content := string(raw)

	for _, name := range []string{"ListProductReceiptMetaByTenant", "GetProductReceiptMetaByProduct"} {
		idx := strings.Index(content, "-- name: "+name)
		if idx < 0 {
			t.Fatalf("query %s not found in catalog.sql", name)
		}
		block := content[idx:]
		if end := strings.Index(block, ";"); end > 0 {
			block = block[:end]
		}
		if !strings.Contains(block, "pu.accounting_role = 'PRIMARY'") {
			t.Fatalf("query %s must filter pu.accounting_role = 'PRIMARY'", name)
		}
	}
}
