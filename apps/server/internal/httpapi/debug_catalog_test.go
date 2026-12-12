package httpapi

import (
	"fmt"
	"testing"

	"lure.local/server/internal/config"
	"lure.local/server/internal/database"
)

func TestDebugCatalogInstall(t *testing.T) {
	for iteration := 0; iteration < 3; iteration++ {
		t.Run(fmt.Sprint(iteration), func(t *testing.T) {
			dsn := fmt.Sprintf("file:%s?mode=memory&cache=shared&_pragma=foreign_keys(1)&_pragma=busy_timeout(5000)", t.Name())
			store, err := database.Open(config.DatabaseConfig{Driver: "sqlite", DSN: dsn})
			if err != nil {
				t.Fatal(err)
			}
			defer store.Close()
			if err := store.Migrate(); err != nil {
				t.Fatal(err)
			}
			type row struct {
				Code   string
				Status string
				Asset  int
			}
			var rows []row
			err = store.ORM.Raw(`
				SELECT c.code, r.status,
				       (SELECT COUNT(*) FROM challenge_runtime_assets a WHERE a.revision_id = r.id) AS asset
				FROM challenges c
				JOIN challenge_revisions r ON r.id = c.current_revision_id
				ORDER BY c.code`).Scan(&rows).Error
			if err != nil {
				t.Fatal(err)
			}
			for _, item := range rows {
				t.Logf("code=%s status=%s asset=%d", item.Code, item.Status, item.Asset)
			}
		})
	}
}
