package partners_test

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	_ "github.com/go-sql-driver/mysql"
	_ "github.com/jackc/pgx/v5/stdlib"
	_ "github.com/mattn/go-sqlite3"

	"github.com/hmmdlthf/golaravel/pkg/database"

	"github.com/golaravel/gofilament-affiliates/partners"
)

// Search finds the text it is given on every store, "%" and "_" included.
// TEST_PG_URL and TEST_MYSQL_DSN add those databases.
func TestStoreSearch(t *testing.T) {
	ctx := context.Background()
	stores := map[string]partners.Store{"memory": partners.NewMemoryStore()}
	open := func(name, driver string, d database.Dialect, dsn string) {
		if dsn == "" {
			return
		}
		db, err := sql.Open(driver, dsn)
		if err != nil {
			t.Fatal(err)
		}
		prefix := fmt.Sprintf("s%d_", time.Now().UnixNano()%1e9)
		s, err := partners.NewSQLStore(db, d, prefix)
		if err == nil {
			err = s.Migrate(ctx)
		}
		if err != nil {
			t.Fatal(name, err)
		}
		t.Cleanup(func() { _, _ = db.Exec("DROP TABLE IF EXISTS " + prefix + "partner_docs"); db.Close() })
		stores[name] = s
	}
	open("sqlite", "sqlite3", database.SQLite, filepath.Join(t.TempDir(), "p.db"))
	open("postgres", "pgx", database.Postgres, os.Getenv("TEST_PG_URL"))
	open("mysql", "mysql", database.MySQL, os.Getenv("TEST_MYSQL_DSN"))
	for name, s := range stores {
		t.Run(name, func(t *testing.T) {
			for id, text := range map[string]string{"p1": "acme ltd", "p2": "50% off!", "p3": `a_b\c`} {
				if err := s.Create(ctx, &partners.Doc{Kind: "k", ID: id, Search: text, Body: []byte(`{}`)}); err != nil {
					t.Fatal(err)
				}
			}
			for q, want := range map[string]string{"ACME": "p1", "50%": "p2", "off!": "p2", "a_b": "p3", `\c`: "p3", "P1": "p1"} {
				list, n, err := s.Find(ctx, "k", partners.Filter{Search: q})
				if err != nil || n != 1 || list[0].ID != want {
					t.Errorf("search %q: %d found, %v", q, n, err)
				}
			}
			if _, n, err := s.Find(ctx, "k", partners.Filter{Search: "a%d"}); err != nil || n != 0 {
				t.Errorf(`"%%" matched as a wildcard: %d, %v`, n, err)
			}
		})
	}
}
