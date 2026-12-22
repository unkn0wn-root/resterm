package sqlite

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/unkn0wn-root/resterm/internal/diag"
	"github.com/unkn0wn-root/resterm/internal/history"
)

const (
	metaMigJSON = "mig_history_json_v1"
)

func (s *Store) MigrateJSON(path string) (int, error) {
	// Legacy import is designed to run once and then get out of the way.
	// It marks completion even when there is nothing to import so startup stays predictable.
	// Existing SQLite rows always win over legacy JSON content.
	db, err := s.handle()
	if err != nil {
		return 0, err
	}

	path = strings.TrimSpace(path)
	if path == "" {
		return 0, nil
	}
	path = filepath.Clean(path)

	// Fast read-only check so normal startups after legacy migration do not take a write lock.
	if done, err := metaHas(db, metaMigJSON); err != nil || done {
		return 0, err
	}

	// Read the legacy file before opening an IMMEDIATE write transaction so
	// fresh installs and read-only databases do not take a write lock when no
	// history.json exists.
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return 0, nil
		}
		return 0, diag.WrapAs(diag.ClassHistory, err, "read legacy history")
	}

	tx, err := db.Begin()
	if err != nil {
		return 0, diag.WrapAs(diag.ClassHistory, err, "begin history migration tx")
	}
	defer func() { _ = tx.Rollback() }()

	// Once this marker exists the legacy import is permanently done.
	// That keeps startup idempotent across restarts and upgrades.
	done, err := metaHas(tx, metaMigJSON)
	if err != nil {
		return 0, err
	}
	if done {
		return 0, nil
	}

	n := 0
	if len(bytes.TrimSpace(data)) != 0 {
		existing, err := rowCount(tx)
		if err != nil {
			return 0, err
		}
		// If SQLite already has rows we treat it as the source of truth and
		// only stamp completion, which avoids merging two diverged histories.
		if existing == 0 {
			var es []history.Entry
			if err := json.Unmarshal(data, &es); err != nil {
				return 0, diag.WrapAs(diag.ClassHistory, err, "parse legacy history")
			}
			for _, e := range es {
				r, err := mkRow(e)
				if err != nil {
					return 0, err
				}
				// Duplicate IDs from legacy data are ignored so one bad file does
				// not abort the whole migration transaction.
				res, err := tx.Exec(qIgnore, r.args()...)
				if err != nil {
					return 0, diag.WrapAs(diag.ClassHistory, err, "insert migrated history row")
				}
				ra, err := res.RowsAffected()
				if err == nil && ra > 0 {
					n++
				}
			}
		}
	}

	if err := metaSet(tx, metaMigJSON, time.Now().UTC().Format(time.RFC3339)); err != nil {
		return 0, err
	}
	if err := tx.Commit(); err != nil {
		return 0, diag.WrapAs(diag.ClassHistory, err, "commit history migration tx")
	}
	return n, nil
}

func rowCount(tx *sql.Tx) (int64, error) {
	var n int64
	if err := tx.QueryRow(`SELECT COUNT(*) FROM hist`).Scan(&n); err != nil {
		return 0, diag.WrapAs(diag.ClassHistory, err, "count history rows")
	}
	return n, nil
}

type queryRower interface {
	QueryRow(query string, args ...any) *sql.Row
}

func metaHas(q queryRower, key string) (bool, error) {
	var v string
	err := q.QueryRow(`SELECT v FROM meta WHERE k = ?`, key).Scan(&v)
	if err == nil {
		return true, nil
	}
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return false, diag.WrapAs(diag.ClassHistory, err, "read history meta")
}

func metaSet(tx *sql.Tx, key, val string) error {
	_, err := tx.Exec(
		`INSERT INTO meta (k, v) VALUES (?, ?)
		 ON CONFLICT(k) DO UPDATE SET v = excluded.v`,
		key,
		val,
	)
	if err != nil {
		return diag.WrapAs(diag.ClassHistory, err, "write history meta")
	}
	return nil
}
