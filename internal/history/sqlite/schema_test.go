package sqlite

import (
	"database/sql"
	"fmt"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/unkn0wn-root/resterm/internal/history"
)

func TestMigrateSchemaFromV1(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "history.db")

	db, err := sql.Open(drv, p)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer func() { _ = db.Close() }()

	if err := applyPragmas(db); err != nil {
		t.Fatalf("pragmas: %v", err)
	}
	if err := applyMigration(db, migs[0]); err != nil {
		t.Fatalf("apply v1: %v", err)
	}
	v, err := schemaVersion(db)
	if err != nil {
		t.Fatalf("schema version: %v", err)
	}
	if v != 1 {
		t.Fatalf("expected schema v1, got %d", v)
	}

	if err := migrateSchema(db); err != nil {
		t.Fatalf("migrate schema: %v", err)
	}
	v, err = schemaVersion(db)
	if err != nil {
		t.Fatalf("schema version after migrate: %v", err)
	}
	if v != schemaVer {
		t.Fatalf("expected schema v%d, got %d", schemaVer, v)
	}

	ok, err := indexExists(db, "idx_hist_method")
	if err != nil {
		t.Fatalf("index check: %v", err)
	}
	if !ok {
		t.Fatalf("expected idx_hist_method to exist")
	}
}

func TestMigrateSchemaFromV2AddsEnvironmentSelection(t *testing.T) {
	p := filepath.Join(t.TempDir(), "history.db")
	db, err := sql.Open(drv, p)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer func() { _ = db.Close() }()

	if err := applyPragmas(db); err != nil {
		t.Fatalf("pragmas: %v", err)
	}
	for _, m := range migs[:2] {
		if err := applyMigration(db, m); err != nil {
			t.Fatalf("apply v%d: %v", m.ver, err)
		}
	}
	if _, err := db.Exec(`
		INSERT INTO hist (id, exec_ns, status_code, dur_ns)
		VALUES ('old', 1, 0, 0)
	`); err != nil {
		t.Fatalf("insert v2 row: %v", err)
	}

	if err := migrateSchema(db); err != nil {
		t.Fatalf("migrate schema: %v", err)
	}
	ok, err := columnExists(db, "env_sel_json")
	if err != nil {
		t.Fatalf("column check: %v", err)
	}
	if !ok {
		t.Fatal("env_sel_json column was not added")
	}
	var n int
	if err := db.QueryRow(`SELECT COUNT(*) FROM hist WHERE id = 'old'`).Scan(&n); err != nil {
		t.Fatalf("query preserved row: %v", err)
	}
	if n != 1 {
		t.Fatalf("v2 row count = %d, want 1", n)
	}
}

func TestMigrateSchemaFromV3AddsSentExact(t *testing.T) {
	p := filepath.Join(t.TempDir(), "history.db")
	db, err := sql.Open(drv, p)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := applyPragmas(db); err != nil {
		_ = db.Close()
		t.Fatalf("pragmas: %v", err)
	}
	for _, m := range migs[:3] {
		if err := applyMigration(db, m); err != nil {
			_ = db.Close()
			t.Fatalf("apply v%d: %v", m.ver, err)
		}
	}
	if _, err := db.Exec(`
		INSERT INTO hist (
			id, id_num, exec_ns, env, req_name, file_path, method, url,
			status, status_code, dur_ns, snippet, req_text, descr
		)
		VALUES (
			'legacy-tunnel', 0, 1, '', '', '', 'DELETE', 'http://internal.svc/item',
			'200 OK', 200, 10, '', 'DELETE http://internal.svc/item', ''
		)
	`); err != nil {
		_ = db.Close()
		t.Fatalf("insert v3 row: %v", err)
	}
	if err := db.Close(); err != nil {
		t.Fatalf("close setup: %v", err)
	}

	s := New(p)
	defer func() { _ = s.Close() }()
	entries, err := s.Entries()
	if err != nil || len(entries) != 1 {
		t.Fatalf("entries = %d, %v, want 1", len(entries), err)
	}
	if entries[0].SentExact {
		t.Fatalf("migrated v3 entry has SentExact = true, want false")
	}
	if entries[0].RequestText != "DELETE http://internal.svc/item" {
		t.Fatalf("migrated v3 RequestText = %q", entries[0].RequestText)
	}
}

func TestMigrateSchemaIdempotent(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "history.db")

	db, err := sql.Open(drv, p)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer func() { _ = db.Close() }()

	if err := migrateSchema(db); err != nil {
		t.Fatalf("migrate first: %v", err)
	}
	if err := migrateSchema(db); err != nil {
		t.Fatalf("migrate second: %v", err)
	}
	v, err := schemaVersion(db)
	if err != nil {
		t.Fatalf("schema version: %v", err)
	}
	if v != schemaVer {
		t.Fatalf("expected schema v%d, got %d", schemaVer, v)
	}
}

func indexExists(db *sql.DB, name string) (bool, error) {
	var n int
	if err := db.QueryRow(
		`SELECT COUNT(*) FROM sqlite_master WHERE type='index' AND name=?`,
		name,
	).Scan(&n); err != nil {
		return false, err
	}
	return n > 0, nil
}

func columnExists(db *sql.DB, name string) (bool, error) {
	rows, err := db.Query(`PRAGMA table_info(hist)`)
	if err != nil {
		return false, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var (
			cid     int
			col     string
			kind    string
			notNull int
			def     any
			pk      int
		)
		if err := rows.Scan(&cid, &col, &kind, &notNull, &def, &pk); err != nil {
			return false, err
		}
		if col == name {
			return true, nil
		}
	}
	return false, rows.Err()
}

func TestConcurrentOpenFreshDB(t *testing.T) {
	const (
		rounds  = 10
		workers = 10
	)
	for round := range rounds {
		p := filepath.Join(t.TempDir(), "history.db")
		start := make(chan struct{})
		errs := make([]error, workers)
		var wg sync.WaitGroup
		for i := range workers {
			wg.Go(func() {
				<-start
				s := New(p)
				defer func() { _ = s.Close() }()
				errs[i] = s.Append(history.Entry{
					ID:         fmt.Sprintf("r%d-w%d", round, i),
					ExecutedAt: time.Now(),
					Method:     "GET",
					URL:        "https://example.test",
				})
			})
		}
		close(start)
		wg.Wait()

		for i, err := range errs {
			if err != nil {
				t.Fatalf("round %d worker %d append: %v", round, i, err)
			}
		}

		check := New(p)
		if err := check.Load(); err != nil {
			_ = check.Close()
			t.Fatalf("round %d reopen after concurrent create: %v", round, err)
		}
		if rec := check.RecoveryInfo(); rec != nil {
			_ = check.Close()
			t.Fatalf("round %d unexpected recovery: %+v", round, rec)
		}
		st, err := check.Stats()
		if err != nil {
			_ = check.Close()
			t.Fatalf("round %d stats: %v", round, err)
		}
		if st.Schema != schemaVer || st.Rows != workers {
			_ = check.Close()
			t.Fatalf("round %d stats = %+v, want schema=%d rows=%d", round, st, schemaVer, workers)
		}
		if err := check.Check(true); err != nil {
			_ = check.Close()
			t.Fatalf("round %d integrity check: %v", round, err)
		}
		if err := check.Close(); err != nil {
			t.Fatalf("round %d close: %v", round, err)
		}
	}
}

func TestConcurrentUpgradeFromV1AndV2(t *testing.T) {
	for _, startVer := range []int{1, 2, 3} {
		t.Run(fmt.Sprintf("v%d", startVer), func(t *testing.T) {
			p := filepath.Join(t.TempDir(), "history.db")
			db, err := sql.Open(drv, p)
			if err != nil {
				t.Fatalf("open: %v", err)
			}
			for _, m := range migs[:startVer] {
				if err := applyMigration(db, m); err != nil {
					_ = db.Close()
					t.Fatalf("apply v%d: %v", m.ver, err)
				}
			}
			if _, err := db.Exec(`
				INSERT INTO hist (id, exec_ns, status_code, dur_ns)
				VALUES ('existing', 1, 200, 10)
			`); err != nil {
				_ = db.Close()
				t.Fatalf("insert row: %v", err)
			}
			if err := db.Close(); err != nil {
				t.Fatalf("close setup: %v", err)
			}

			const workers = 8
			start := make(chan struct{})
			errs := make([]error, workers)
			var wg sync.WaitGroup
			for i := range workers {
				wg.Go(func() {
					<-start
					s := New(p)
					defer func() { _ = s.Close() }()
					errs[i] = s.Load()
				})
			}
			close(start)
			wg.Wait()
			for i, err := range errs {
				if err != nil {
					t.Fatalf("worker %d load: %v", i, err)
				}
			}

			check := New(p)
			defer func() { _ = check.Close() }()
			if err := check.Load(); err != nil {
				t.Fatalf("reopen: %v", err)
			}
			if rec := check.RecoveryInfo(); rec != nil {
				t.Fatalf("unexpected recovery: %+v", rec)
			}
			st, err := check.Stats()
			if err != nil {
				t.Fatalf("stats: %v", err)
			}
			if st.Schema != schemaVer || st.Rows != 1 {
				t.Fatalf("stats = %+v, want schema=%d rows=1", st, schemaVer)
			}
		})
	}
}

func TestApplyMigrationDoesNotDowngradeAndSerializesNonIdempotentDDL(t *testing.T) {
	p := filepath.Join(t.TempDir(), "history.db")
	setup := New(p)
	if err := setup.Load(); err != nil {
		t.Fatalf("load: %v", err)
	}
	if err := setup.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}

	db, err := sql.Open(drv, p)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer func() { _ = db.Close() }()

	// Re-applying older migrations must never downgrade user_version.
	for _, m := range migs[:2] {
		if err := applyMigration(db, m); err != nil {
			t.Fatalf("re-apply v%d: %v", m.ver, err)
		}
		v, err := schemaVersion(db)
		if err != nil {
			t.Fatalf("schema version: %v", err)
		}
		if v != schemaVer {
			t.Fatalf("user_version after re-applying v%d = %d, want %d", m.ver, v, schemaVer)
		}
	}

	// Concurrent non-idempotent ALTER TABLE across separate handles must succeed once without error.
	extra := mig{
		ver: schemaVer + 1,
		qs:  []string{`ALTER TABLE hist ADD COLUMN test_col TEXT;`},
	}
	const workers = 8
	start := make(chan struct{})
	errs := make([]error, workers)
	var wg sync.WaitGroup
	for i := range workers {
		wg.Go(func() {
			<-start
			uri, err := storeURI(p)
			if err != nil {
				errs[i] = err
				return
			}
			h, err := sql.Open(drv, uri)
			if err != nil {
				errs[i] = err
				return
			}
			defer func() { _ = h.Close() }()
			h.SetMaxOpenConns(1)
			errs[i] = applyMigration(h, extra)
		})
	}
	close(start)
	wg.Wait()

	for i, err := range errs {
		if err != nil {
			t.Fatalf("worker %d applyMigration: %v", i, err)
		}
	}
	v, err := schemaVersion(db)
	if err != nil {
		t.Fatalf("schema version: %v", err)
	}
	if v != schemaVer+1 {
		t.Fatalf("user_version = %d, want %d", v, schemaVer+1)
	}
}

func TestMigrateSchemaRepairsStuckUserVersion(t *testing.T) {
	for _, stuckVer := range []int{1, 2, 3} {
		t.Run(fmt.Sprintf("stuck_v%d", stuckVer), func(t *testing.T) {
			p := filepath.Join(t.TempDir(), "history.db")
			s := New(p)
			if err := s.Append(history.Entry{
				ID:         "saved",
				ExecutedAt: time.Now(),
				Method:     "GET",
			}); err != nil {
				t.Fatalf("append: %v", err)
			}
			if err := s.Close(); err != nil {
				t.Fatalf("close: %v", err)
			}

			db, err := sql.Open(drv, p)
			if err != nil {
				t.Fatalf("open: %v", err)
			}
			if _, err := db.Exec(fmt.Sprintf("PRAGMA user_version = %d;", stuckVer)); err != nil {
				_ = db.Close()
				t.Fatalf("downgrade user_version: %v", err)
			}
			if err := db.Close(); err != nil {
				t.Fatalf("close raw db: %v", err)
			}

			reopen := New(p)
			defer func() { _ = reopen.Close() }()
			if err := reopen.Load(); err != nil {
				t.Fatalf("reopen stuck db: %v", err)
			}
			if rec := reopen.RecoveryInfo(); rec != nil {
				t.Fatalf("unexpected recovery: %+v", rec)
			}
			st, err := reopen.Stats()
			if err != nil {
				t.Fatalf("stats: %v", err)
			}
			if st.Schema != schemaVer || st.Rows != 1 {
				t.Fatalf("stats = %+v, want schema=%d rows=1", st, schemaVer)
			}
		})
	}
}
