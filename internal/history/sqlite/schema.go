package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math/rand/v2"
	"strconv"
	"strings"
	"time"

	sqlitedrv "modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"

	"github.com/unkn0wn-root/resterm/internal/diag"
)

const (
	schemaVer = 4

	// The history db and backup targets wait this long for locks other connections hold.
	busyTimeout = 5 * time.Second

	busyRetryMin = 5 * time.Millisecond
	busyRetryMax = 50 * time.Millisecond
)

type mig struct {
	ver int
	qs  []string
	fn  func(context.Context, *sql.Conn) error
}

type integrityCheckError struct {
	Check  string
	Result string
}

func (e *integrityCheckError) Error() string {
	if e.Result == "" {
		return "history " + e.Check + " failed"
	}
	return "history " + e.Check + " failed: " + e.Result
}

// Connection-scoped pragmas that do not modify the database header.
// Applied on every open and also encoded in storeURI for pooled reconnects.
var connPragmas = []string{
	fmt.Sprintf("PRAGMA busy_timeout=%d;", busyTimeout.Milliseconds()),
	`PRAGMA synchronous=FULL;`,
	`PRAGMA foreign_keys=ON;`,
	`PRAGMA temp_store=MEMORY;`,
}

var migs = []mig{
	{
		ver: 1,
		qs: []string{
			`CREATE TABLE IF NOT EXISTS meta (
				k TEXT PRIMARY KEY,
				v TEXT NOT NULL
			);`,
			`CREATE TABLE IF NOT EXISTS hist (
				id TEXT PRIMARY KEY,
				id_num INTEGER,
				exec_ns INTEGER NOT NULL,
				env TEXT,
				req_name TEXT,
				file_path TEXT,
				file_norm TEXT,
				method TEXT,
				url TEXT,
				status TEXT,
				status_code INTEGER NOT NULL,
				dur_ns INTEGER NOT NULL,
				snippet TEXT,
				req_text TEXT,
				descr TEXT,
				tags_json BLOB,
				prof_json BLOB,
				trace_json BLOB,
				cmp_json BLOB
			);`,
			`CREATE INDEX IF NOT EXISTS idx_hist_exec ON hist(exec_ns DESC, id_num DESC, id DESC);`,
			`CREATE INDEX IF NOT EXISTS idx_hist_req ON hist(req_name, exec_ns DESC, id_num DESC, id DESC);`,
			`CREATE INDEX IF NOT EXISTS idx_hist_url ON hist(url, exec_ns DESC, id_num DESC, id DESC);`,
			`CREATE INDEX IF NOT EXISTS idx_hist_wf ON hist(method, req_name, exec_ns DESC, id_num DESC, id DESC);`,
			`CREATE INDEX IF NOT EXISTS idx_hist_file ON hist(file_norm, exec_ns DESC, id_num DESC, id DESC);`,
		},
	},
	{
		ver: 2,
		qs: []string{
			`CREATE INDEX IF NOT EXISTS idx_hist_method ON hist(method, exec_ns DESC, id_num DESC, id DESC);`,
		},
	},
	{
		ver: 3,
		fn:  migrateV3EnvSelection,
	},
	{
		ver: 4,
		fn:  migrateV4SentExact,
	},
}

func migrateV3EnvSelection(ctx context.Context, conn *sql.Conn) error {
	exists, err := connColumnExists(ctx, conn, "hist", "env_sel_json")
	if err != nil {
		return err
	}
	if exists {
		return nil
	}
	_, err = conn.ExecContext(ctx, `ALTER TABLE hist ADD COLUMN env_sel_json BLOB;`)
	return err
}

func migrateV4SentExact(ctx context.Context, conn *sql.Conn) error {
	exists, err := connColumnExists(ctx, conn, "hist", "sent_exact")
	if err != nil {
		return err
	}
	if exists {
		return nil
	}
	_, err = conn.ExecContext(ctx, `ALTER TABLE hist ADD COLUMN sent_exact INTEGER NOT NULL DEFAULT 0;`)
	return err
}

func connColumnExists(ctx context.Context, conn *sql.Conn, table, name string) (bool, error) {
	rows, err := conn.QueryContext(ctx, "PRAGMA table_info("+table+");")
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
		if strings.EqualFold(col, name) {
			return true, nil
		}
	}
	return false, rows.Err()
}

func isBusyErr(err error) bool {
	var se *sqlitedrv.Error
	return errors.As(err, &se) && se.Code()&0xff == sqlite3.SQLITE_BUSY
}

// retryBusy retries operations that can fail immediately with SQLITE_BUSY
// despite busy_timeout (notably lock-upgrade deadlocks when switching a new
// database from DELETE to WAL mode).
func retryBusy(deadline time.Time, fn func() error) error {
	delay := busyRetryMin
	for {
		err := fn()
		if err == nil || !isBusyErr(err) {
			return err
		}
		rem := time.Until(deadline)
		if rem <= 0 {
			return err
		}
		wait := min(delay+rand.N(delay), rem)
		time.Sleep(wait)
		delay = min(delay*2, busyRetryMax)
	}
}

func applyPragmas(db *sql.DB) error {
	ctx := context.Background()
	conn, err := db.Conn(ctx)
	if err != nil {
		return diag.WrapAs(diag.ClassHistory, err, "acquire history db conn")
	}
	defer func() { _ = conn.Close() }()
	return applyPragmasConn(ctx, conn, time.Now().Add(busyTimeout))
}

func applyPragmasConn(ctx context.Context, conn *sql.Conn, deadline time.Time) error {
	for _, q := range connPragmas {
		if _, err := conn.ExecContext(ctx, q); err != nil {
			return diag.WrapAs(diag.ClassHistory, err, "apply history pragma")
		}
	}
	return ensureWAL(ctx, conn, deadline)
}

// ensureWAL switches the database to WAL mode when needed. Checking the current
// mode first avoids write locks on already-initialized databases, and retryBusy
// recovers from SQLite's immediate SQLITE_BUSY on concurrent DELETE->WAL upgrades.
func ensureWAL(ctx context.Context, conn *sql.Conn, deadline time.Time) error {
	err := retryBusy(deadline, func() error {
		var mode string
		if err := conn.QueryRowContext(ctx, `PRAGMA journal_mode;`).Scan(&mode); err != nil {
			return err
		}
		if strings.EqualFold(mode, "wal") {
			return nil
		}
		return conn.QueryRowContext(ctx, `PRAGMA journal_mode=WAL;`).Scan(&mode)
	})
	if err != nil {
		return diag.WrapAs(diag.ClassHistory, err, "apply history pragma")
	}
	return nil
}

func schemaVersion(db *sql.DB) (int, error) {
	var v int
	if err := db.QueryRow(`PRAGMA user_version;`).Scan(&v); err != nil {
		return 0, diag.WrapAs(diag.ClassHistory, err, "read history schema version")
	}
	return v, nil
}

func schemaVersionConn(ctx context.Context, conn *sql.Conn, deadline time.Time) (int, error) {
	var v int
	err := retryBusy(deadline, func() error {
		return conn.QueryRowContext(ctx, `PRAGMA user_version;`).Scan(&v)
	})
	if err != nil {
		return 0, diag.WrapAs(diag.ClassHistory, err, "read history schema version")
	}
	return v, nil
}

func setSchemaVersionConn(ctx context.Context, conn *sql.Conn, v int) error {
	q := "PRAGMA user_version = " + strconv.Itoa(v)
	if _, err := conn.ExecContext(ctx, q); err != nil {
		return diag.WrapAs(diag.ClassHistory, err, "set history schema version")
	}
	return nil
}

func beginImmediate(ctx context.Context, conn *sql.Conn, deadline time.Time) error {
	err := retryBusy(deadline, func() error {
		_, err := conn.ExecContext(ctx, `BEGIN IMMEDIATE;`)
		return err
	})
	if err != nil {
		return diag.WrapAs(diag.ClassHistory, err, "begin history schema migration tx")
	}
	return nil
}

func migrateSchema(db *sql.DB) error {
	ctx := context.Background()
	deadline := time.Now().Add(busyTimeout)
	conn, err := db.Conn(ctx)
	if err != nil {
		return diag.WrapAs(diag.ClassHistory, err, "acquire history db conn")
	}
	defer func() { _ = conn.Close() }()

	// Schema upgrades are forward only and conservative.
	// If the file is newer than this build understands, it stops instead of guessing.
	// That protects user data from accidental downgrade writes.
	if err := applyPragmasConn(ctx, conn, deadline); err != nil {
		return err
	}

	v, err := schemaVersionConn(ctx, conn, deadline)
	if err != nil {
		return err
	}
	// Opening a database created by a newer build is rejected early.
	// Continuing would risk silent damage from unknown schema changes.
	if v > schemaVer {
		return newerSchemaError(v)
	}
	if v == schemaVer {
		return nil
	}
	return migrateLocked(ctx, conn, deadline)
}

func migrateLocked(ctx context.Context, conn *sql.Conn, deadline time.Time) error {
	if err := beginImmediate(ctx, conn, deadline); err != nil {
		return err
	}
	committed := false
	defer func() {
		if !committed {
			_, _ = conn.ExecContext(context.Background(), `ROLLBACK;`)
		}
	}()

	// Re-read user_version under the write lock so concurrent openers never
	// re-apply migrations or downgrade user_version after another process finished.
	v, err := schemaVersionConn(ctx, conn, deadline)
	if err != nil {
		return err
	}
	if v > schemaVer {
		return newerSchemaError(v)
	}
	if v == schemaVer {
		return nil
	}

	for _, m := range migs {
		if m.ver <= v {
			continue
		}
		if err := execMigration(ctx, conn, m); err != nil {
			return err
		}
		if err := setSchemaVersionConn(ctx, conn, m.ver); err != nil {
			return err
		}
		v = m.ver
	}

	if v != schemaVer {
		return diag.Newf(
			diag.ClassHistory,
			"history schema migration incomplete: got %d want %d",
			v,
			schemaVer,
		)
	}
	if _, err := conn.ExecContext(ctx, `COMMIT;`); err != nil {
		return diag.WrapAs(diag.ClassHistory, err, "commit history schema migration tx")
	}
	committed = true
	return nil
}

func applyMigration(db *sql.DB, m mig) error {
	ctx := context.Background()
	deadline := time.Now().Add(busyTimeout)
	conn, err := db.Conn(ctx)
	if err != nil {
		return diag.WrapAs(diag.ClassHistory, err, "acquire history db conn")
	}
	defer func() { _ = conn.Close() }()

	if err := beginImmediate(ctx, conn, deadline); err != nil {
		return err
	}
	committed := false
	defer func() {
		if !committed {
			_, _ = conn.ExecContext(context.Background(), `ROLLBACK;`)
		}
	}()

	v, err := schemaVersionConn(ctx, conn, deadline)
	if err != nil {
		return err
	}
	if v >= m.ver {
		return nil
	}
	if err := execMigration(ctx, conn, m); err != nil {
		return err
	}
	if err := setSchemaVersionConn(ctx, conn, m.ver); err != nil {
		return err
	}
	if _, err := conn.ExecContext(ctx, `COMMIT;`); err != nil {
		return diag.WrapAs(diag.ClassHistory, err, "commit history schema migration tx")
	}
	committed = true
	return nil
}

func execMigration(ctx context.Context, conn *sql.Conn, m mig) error {
	if m.fn != nil {
		if err := m.fn(ctx, conn); err != nil {
			return diag.WrapAsf(diag.ClassHistory, err, "apply history schema migration v%d", m.ver)
		}
		return nil
	}
	for _, q := range m.qs {
		if _, err := conn.ExecContext(ctx, q); err != nil {
			return diag.WrapAsf(diag.ClassHistory, err, "apply history schema migration v%d", m.ver)
		}
	}
	return nil
}

func newerSchemaError(v int) error {
	return diag.Newf(
		diag.ClassHistory,
		"history schema version %d is newer than supported %d",
		v,
		schemaVer,
	)
}

func checkDB(db *sql.DB, full bool) error {
	checkName := "quick_check"
	q := `PRAGMA quick_check;`
	// Quick checks are cheap enough for regular startup validation.
	// Full checks stay opt in because they are much slower on big files.
	if full {
		checkName = "integrity_check"
		q = `PRAGMA integrity_check;`
	}

	rs, err := db.Query(q)
	if err != nil {
		return diag.WrapAs(diag.ClassHistory, err, "run history integrity check")
	}
	defer func() { _ = rs.Close() }()

	ok := false
	for rs.Next() {
		var v string
		if err := rs.Scan(&v); err != nil {
			return diag.WrapAs(diag.ClassHistory, err, "scan history integrity check")
		}
		if v != "ok" {
			return diag.WrapAs(
				diag.ClassHistory,
				&integrityCheckError{Check: checkName, Result: v},
				"run history integrity check",
			)
		}
		ok = true
	}
	if err := rs.Err(); err != nil {
		return diag.WrapAs(diag.ClassHistory, err, "iterate history integrity check")
	}
	if !ok {
		return diag.WrapAs(
			diag.ClassHistory,
			&integrityCheckError{Check: checkName, Result: "empty result"},
			"run history integrity check",
		)
	}
	return nil
}
