package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"log"
	"path/filepath"
	"strconv"
	"strings"
)

// EventSink is where a card's history goes. A sink is one or both of:
//
//   - Hot: it serves Recent, "this card's last N events", asked every time a card opens.
//   - Cold: a durable, write-only trail that nothing on the board reads.
//
// A store writes every event to its hot sink and to any cold sinks.
type EventSink interface {
	// Append records one event. A hot sink's Append is synchronous and on the
	// halt path, because the board depends on the read it feeds. A cold sink's
	// Append is best effort and must never fail the caller.
	Append(taskID string, e *Event) error
	// Recent returns the newest limit events, oldest first. A cold sink that
	// does not serve reads returns ErrRecentUnsupported.
	Recent(taskID string, limit int) ([]*Event, error)
}

// ErrRecentUnsupported is returned by Recent on a write-only cold sink.
var ErrRecentUnsupported = errors.New("event sink does not serve Recent")

// configureSinks wires the hot and cold sinks from the event_sink setting. It is called once at Open, after migrate,
// with the db path so a file sink can put its logs beside the database. An unset or `db` setting adds no cold sink.
//
// A setting this build cannot honour is logged and skipped, because a cold trail must never stop the daemon starting.
func (s *Store) configureSinks(dbPath string) {
	s.configureHotWindow()

	raw, err := s.Setting(SettingEventSink)
	if err != nil {
		log.Printf("event sink: reading %s: %v; using db only", SettingEventSink, err)
		return
	}
	names := splitSinkNames(raw)
	if len(names) == 0 {
		s.configureColdKinds() // only logs, since there is no cold sink to route to
		return                 // default: hot db, no cold, already set in Open
	}

	// The first name is the hot sink. Only `db` can serve Recent in this phase,
	// so anything else there is refused and the default db hot sink stands.
	if names[0] != "db" {
		log.Printf("event sink: hot sink %q is not supported (only db serves reads); using db", names[0])
	}

	logsDir := filepath.Join(filepath.Dir(dbPath), "events")
	for _, name := range names[1:] {
		switch name {
		case "db":
			// The db is the hot sink; naming it again as a cold sink would write
			// every event to the table twice. Ignore rather than double-write.
			log.Printf("event sink: %q is the hot sink and cannot also be a cold sink; ignoring", name)
		case "file":
			fs, err := newFileSink(logsDir)
			if err != nil {
				log.Printf("event sink: file sink disabled: %v", err)
				continue
			}
			s.cold = append(s.cold, fs)
		default:
			log.Printf("event sink: unknown sink %q; ignoring", name)
		}
	}
	s.configureColdKinds()
}

// dbPinnedKinds are the event kinds the db must keep whatever event_cold_kinds
// says, because the store reads them back from the table: `created` is how
// HistoryRolledOff tells a rolled-off card, and `submitted` feeds
// LatestAgentReports.
var dbPinnedKinds = map[string]bool{EventCreated: true, EventSubmitted: true}

// configureColdKinds reads event_cold_kinds and routes the named kinds to the cold sinks alone. It runs after the cold
// sinks are wired: with none, the whole setting is logged and ignored, so no history is lost. Pinned kinds are skipped
// with a log line and the rest still apply.
func (s *Store) configureColdKinds() {
	raw, err := s.Setting(SettingEventColdKinds)
	if err != nil {
		log.Printf("event sink: reading %s: %v; every kind stays in the db", SettingEventColdKinds, err)
		return
	}
	kinds := splitSinkNames(raw)
	if len(kinds) == 0 {
		return // default: every kind goes to the db
	}
	if len(s.cold) == 0 {
		log.Printf("event sink: %s = %q needs a cold sink in %s; every kind stays in the db",
			SettingEventColdKinds, raw, SettingEventSink)
		return
	}
	for _, k := range kinds {
		if dbPinnedKinds[k] {
			log.Printf("event sink: %q is read back from the db and cannot be cold-only; keeping it", k)
			continue
		}
		if s.coldOnly == nil {
			s.coldOnly = map[string]bool{}
		}
		s.coldOnly[k] = true
	}
}

// configureHotWindow reads the byte bound and sets it on the db hot sink. Only a positive value sets one. Any other
// value leaves the sink unbounded, and a bad one is logged.
func (s *Store) configureHotWindow() {
	raw, err := s.Setting(SettingEventWindowBytes)
	if err != nil {
		log.Printf("event sink: reading %s: %v; hot window left unbounded", SettingEventWindowBytes, err)
		return
	}
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return // default: unbounded
	}
	n, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || n <= 0 {
		log.Printf("event sink: %s = %q is not a positive number of bytes; hot window left unbounded",
			SettingEventWindowBytes, raw)
		return
	}
	if db, ok := s.hot.(*dbSink); ok {
		db.windowBytes = n
	}
}

// splitSinkNames turns the comma-separated setting into a trimmed, lower-cased
// list, dropping blanks. An empty result means "use the default".
func splitSinkNames(raw string) []string {
	var out []string
	for _, part := range strings.Split(raw, ",") {
		p := strings.ToLower(strings.TrimSpace(part))
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}

// dbSink is the event table as a sink, the default hot one. It borrows the store's *sql.DB, and every call runs inside
// the store's guard.
type dbSink struct {
	db *sql.DB

	// windowBytes is the per-card bound in bytes of payload. Zero means unbounded. A positive value rolls the oldest
	// events off a card after each append. Set once at Open, before any Append.
	windowBytes int64
}

func newDBSink(db *sql.DB) *dbSink { return &dbSink{db: db} }

// Append writes one row to the event table. The id, timestamp and payload are already on the Event, so every sink
// agrees on them. When a window is set, the oldest events for this card roll off after the insert.
func (d *dbSink) Append(taskID string, e *Event) error { return d.appendOn(d.db, taskID, e) }

// appendOn is Append on a given connection, so an event can be part of the
// caller's transaction. An `exited` event and the work item it ends commit
// together or not at all. See tx.go.
func (d *dbSink) appendOn(q querier, taskID string, e *Event) error {
	if _, err := q.Exec(`INSERT INTO event (id, task_id, at, kind, payload) VALUES (?,?,?,?,?)`,
		e.ID, taskID, ts(e.At), e.Kind, string(e.Payload)); err != nil {
		return err
	}
	if d.windowBytes > 0 {
		return d.rollOff(q, taskID, d.windowBytes)
	}
	return nil
}

// rollOff deletes the oldest events for a card until the retained payload bytes fit the window. It always keeps the
// newest event, even one larger than the window.
//
// An event is dropped once the running total, newest first, already fills the window. Payload is counted as a blob, so
// the measure is bytes and not runes.
func (d *dbSink) rollOff(q querier, taskID string, windowBytes int64) error {
	_, err := q.Exec(
		`DELETE FROM event
		 WHERE task_id = ?1
		   AND id IN (
		     SELECT id FROM (
		       SELECT id, SUM(LENGTH(CAST(payload AS BLOB))) OVER (
		                    ORDER BY at DESC, id DESC
		                    ROWS BETWEEN UNBOUNDED PRECEDING AND CURRENT ROW
		                  ) AS running
		       FROM event WHERE task_id = ?1
		     ) WHERE running > ?2
		   )
		   AND id <> (SELECT id FROM event WHERE task_id = ?1 ORDER BY at DESC, id DESC LIMIT 1)`,
		taskID, windowBytes)
	return err
}

// Recent returns the newest limit events, oldest first within that window. So the query takes the newest and the result
// is reversed.
//
// `id` breaks ties in the same direction as `at`, because a hook can write two events inside one millisecond.
func (d *dbSink) Recent(taskID string, limit int) ([]*Event, error) {
	rows, err := d.db.Query(
		`SELECT id, task_id, at, kind, payload FROM event
		 WHERE task_id = ? ORDER BY at DESC, id DESC LIMIT ?`, taskID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*Event
	for rows.Next() {
		var (
			e       Event
			at, pay string
		)
		if err := rows.Scan(&e.ID, &e.TaskID, &at, &e.Kind, &pay); err != nil {
			return nil, err
		}
		if e.At, err = parseTS(at); err != nil {
			return nil, err
		}
		e.Payload = json.RawMessage(pay)
		out = append(out, &e)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	// Newest-first came back, oldest-first goes out. In place, since the slice
	// is bounded by `limit` and is nobody else's yet.
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	return out, nil
}
