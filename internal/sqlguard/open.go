package sqlguard

import (
	"database/sql"
	"fmt"
	"strings"
	"time"
)

// AutoVacuumModeIncremental is the value PRAGMA auto_vacuum reports for incremental mode. 0 is none, 1 is full.
const AutoVacuumModeIncremental = 2

// AutoVacuumIncremental reads back whether the open database is in incremental auto_vacuum mode.
func AutoVacuumIncremental(db *sql.DB) (bool, error) {
	var mode int
	if err := db.QueryRow("PRAGMA auto_vacuum").Scan(&mode); err != nil {
		return false, err
	}
	return mode == AutoVacuumModeIncremental, nil
}

// Pragmas puts a freshly opened database on the settings every store runs on: one writer, busy_timeout first so two
// openers meet patience, auto_vacuum on a fresh file before any table exists, then WAL. A lost race is asked again.
// On failure the db is closed.
func Pragmas(db *sql.DB, fresh bool) error {
	db.SetMaxOpenConns(1)
	if _, err := db.Exec("PRAGMA busy_timeout = 5000"); err != nil {
		_ = db.Close()
		return fmt.Errorf("PRAGMA busy_timeout = 5000: %w", err)
	}
	if fresh {
		if err := retryExec(db, "PRAGMA auto_vacuum = INCREMENTAL"); err != nil {
			_ = db.Close()
			return err
		}
	}
	for _, pragma := range []string{
		"PRAGMA journal_mode = WAL",
		"PRAGMA foreign_keys = ON",
		"PRAGMA synchronous = NORMAL",
	} {
		if err := retryExec(db, pragma); err != nil {
			_ = db.Close()
			return err
		}
	}
	return nil
}

// retryExec asks again while another opener holds the file: switching to WAL answers SQLITE_BUSY without waiting.
func retryExec(db *sql.DB, pragma string) error {
	_, err := db.Exec(pragma)
	for try := 0; try < 20 && err != nil && RaceLost(err); try++ {
		time.Sleep(25 * time.Millisecond)
		_, err = db.Exec(pragma)
	}
	if err != nil {
		return fmt.Errorf("%s: %w", pragma, err)
	}
	return nil
}

// Migrate runs migrate, and again while it fails only because another opener created a table first. Every
// migration tolerates being there, so the second run sees the winner's work.
func Migrate(migrate func() error) error {
	err := migrate()
	for try := 0; try < 5 && err != nil && RaceLost(err); try++ {
		time.Sleep(time.Duration(try+1) * 20 * time.Millisecond)
		err = migrate()
	}
	return err
}

// Integrity asks SQLite whether the file is intact. `quick_check` reads the same structural damage as
// `integrity_check` without walking every index. The answer is the single word `ok` when nothing is wrong.
func Integrity(db *sql.DB, who string) error {
	rows, err := db.Query("PRAGMA quick_check(1)")
	if err != nil {
		return fmt.Errorf("this does not open as a database: %w", err)
	}
	defer rows.Close()
	var said []string
	for rows.Next() {
		var line string
		if err := rows.Scan(&line); err != nil {
			return fmt.Errorf("checking the database: %w", err)
		}
		said = append(said, line)
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("checking the database: %w", err)
	}
	if len(said) == 1 && strings.EqualFold(said[0], "ok") {
		return nil
	}
	return fmt.Errorf("%s's database is damaged and it will not start on it: %s", who, strings.Join(said, "; "))
}
