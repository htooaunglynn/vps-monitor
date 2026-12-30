package database

import (
	"database/sql"
	"path/filepath"
	"testing"
)

func scalar(t *testing.T, db *sql.DB, query string) int {
	t.Helper()
	var n int
	if err := db.QueryRowContext(t.Context(), query).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestStartup(t *testing.T) {
	path := filepath.Join(t.TempDir(), "test ?#.db")
	for start := 1; start <= 2; start++ {
		db, err := Open(t.Context(), path)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { db.Close() })
		if scalar(t, db, "PRAGMA user_version") != 1 ||
			scalar(t, db, "SELECT count(*) FROM sqlite_schema WHERE type='table'") != 4 ||
			scalar(t, db, "PRAGMA foreign_keys") != 1 || scalar(t, db, "PRAGMA busy_timeout") <= 0 {
			t.Fatal("unexpected schema or connection settings")
		}
		if start == 1 {
			if _, err := db.Exec("INSERT INTO settings VALUES ('disk_warning', '85', 1)"); err != nil {
				t.Fatal(err)
			}
		} else if scalar(t, db, "SELECT value_json FROM settings WHERE key='disk_warning'") != 85 {
			t.Fatal("setting lost on restart")
		}
		if err := db.Close(); err != nil {
			t.Fatal(err)
		}
	}
}

func TestMigrationRollback(t *testing.T) {
	db, err := Open(t.Context(), filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	broken := append(migrations, "CREATE TABLE partial(id INTEGER); INVALID SQL;")
	if err := migrate(t.Context(), db, broken); err == nil {
		t.Fatal("broken migration accepted")
	}
	if scalar(t, db, "PRAGMA user_version") != 1 ||
		scalar(t, db, "SELECT count(*) FROM sqlite_schema WHERE name='partial'") != 0 {
		t.Fatal("partial migration persisted")
	}
	if err := migrate(t.Context(), db, append(migrations, "CREATE TABLE partial(id INTEGER)")); err != nil {
		t.Fatal(err)
	}
	if scalar(t, db, "PRAGMA user_version") != 2 || migrate(t.Context(), db, migrations) == nil {
		t.Fatal("expected version 2 and refusal to downgrade")
	}
}

func TestConstraints(t *testing.T) {
	db, err := Open(t.Context(), filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, query := range []string{
		"INSERT INTO metric_snapshots VALUES(NULL,'dev','system',0,1,2,50,100,25,'/',10,20)",
		"INSERT INTO alerts VALUES(NULL,'dev','system','disk','/','warning',1,1,NULL,90)",
		"INSERT INTO notification_logs(event_key,destination_alias,safe_payload,state) VALUES('daily','mock','{}','pending')",
	} {
		if _, err := db.Exec(query); err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(query); err == nil {
			t.Fatalf("accepted duplicate: %s", query)
		}
	}
	for _, query := range []string{
		"UPDATE metric_snapshots SET memory_available_bytes = 101",
		"UPDATE metric_snapshots SET cpu_percent = -1",
		"UPDATE metric_snapshots SET disk_used_bytes = 0, disk_available_bytes = 0",
		"UPDATE notification_logs SET alert_id = 999",
		"INSERT INTO settings VALUES('unknown','1',1)",
	} {
		if _, err := db.Exec(query); err == nil {
			t.Fatalf("accepted invalid data: %s", query)
		}
	}
}
