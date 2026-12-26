package session

import (
	"bytes"
	"context"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

const codexHeadReadBytes = 256 * 1024

type codexIndex struct {
	once  sync.Once
	db    string
	dirs  sync.Map // workspace -> *threadList
	files sync.Map // rollout path -> *rolloutHead
}

type workspace struct{ dir, canonical string }
type threadList struct {
	once sync.Once
	rows []CodexThreadRow
}
type rolloutHead struct {
	once  sync.Once
	token string
}

func (s *Scan) discoverCodex(token, dir string, started time.Time, exclude map[string]bool) (string, bool) {
	if token == "" {
		return "", false
	}
	index := &s.codex
	index.once.Do(func() {
		if home := s.opts.codexHome(); home != "" {
			index.db = findLatestCodexStateDB(home)
		}
	})
	query := s.opts.CodexSQLiteQuery
	if query == nil {
		if index.db == "" {
			return "", false
		}
		query = queryCodexSQLite
	}
	// Query each workspace once, even if many roles were started there at
	// different times. A single-pane probe can use a narrower SQL cutoff.
	key := workspace{dir, cleanAbs(dir)}
	value, _ := index.dirs.LoadOrStore(key, &threadList{})
	threads := value.(*threadList)
	threads.once.Do(func() {
		var dirs []string
		if dir != "" {
			dirs = append(dirs, dir)
			if key.canonical != dir {
				dirs = append(dirs, key.canonical)
			}
		}
		if rows, err := query(index.db, dirs, s.minCreated); err == nil {
			threads.rows = rows
		}
	})
	match := ""
	min := cutoff(started)
	for _, row := range threads.rows {
		if row.ID == "" || row.RolloutPath == "" || exclude[row.ID] || row.CreatedUnix > 0 && row.CreatedUnix < min {
			continue
		}
		value, _ := index.files.LoadOrStore(row.RolloutPath, &rolloutHead{})
		head := value.(*rolloutHead)
		head.once.Do(func() { head.token = readMarker(row.RolloutPath) })
		if head.token != token {
			continue
		}
		if match != "" && match != row.ID {
			return "", false
		}
		match = row.ID
	}
	return match, match != ""
}

var markerPattern = regexp.MustCompile(`\[rex-ade-pane:([^\]\r\n]{1,128})\]`)

// Store only one unambiguous correlation token from a bounded regular file.
// A copied prompt in the transcript must not link two roles to one rollout.
func readMarker(path string) string {
	if !persisted(path) {
		return ""
	}
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, codexHeadReadBytes))
	if err != nil {
		return ""
	}
	token := ""
	for _, marker := range markerPattern.FindAllSubmatch(data, -1) {
		if token != "" && token != string(marker[1]) {
			return ""
		}
		token = string(marker[1])
	}
	return token
}

// Codex versions the database numerically. Ignore backups, WAL sidecars,
// directories, and signed or non-numeric suffixes.
func findLatestCodexStateDB(home string) string {
	entries, err := os.ReadDir(home)
	if err != nil {
		return ""
	}
	var version uint64
	var best string
	for _, e := range entries {
		name := e.Name()
		if !strings.HasPrefix(name, "state_") || !strings.HasSuffix(name, ".sqlite") {
			continue
		}
		n, err := strconv.ParseUint(strings.TrimSuffix(strings.TrimPrefix(name, "state_"), ".sqlite"), 10, 64)
		if err != nil || n < version {
			continue
		}
		path := filepath.Join(home, name)
		if info, err := os.Stat(path); err == nil && info.Mode().IsRegular() {
			best, version = path, n
		}
	}
	return best
}

// codexSQLiteArgs builds a bounded query with no access to the user's
// sqlite3 init file. The CLI consumes each argument directly.
func codexSQLiteArgs(dbPath string, workDirs []string, minCreatedUnix int64) []string {
	var filters []string
	if minCreatedUnix > 0 {
		filters = append(filters, fmt.Sprintf("created_at >= %d", minCreatedUnix))
	}
	if len(workDirs) > 0 {
		quoted := make([]string, len(workDirs))
		for i, d := range workDirs {
			quoted[i] = "'" + strings.ReplaceAll(d, "'", "''") + "'"
		}
		filters = append(filters, "cwd IN ("+strings.Join(quoted, ",")+")")
	}
	// Hex keeps tabs and newlines in paths from becoming extra rows.
	query := "SELECT hex(id),hex(rollout_path),created_at FROM threads"
	if len(filters) > 0 {
		query += " WHERE " + strings.Join(filters, " AND ")
	}
	query += " ORDER BY created_at DESC LIMIT 24;"
	return []string{"-batch", "-readonly", "-init", os.DevNull, "-noheader", "-separator", "\t", dbPath, query}
}

func queryCodexSQLite(dbPath string, workDirs []string, minCreatedUnix int64) ([]CodexThreadRow, error) {
	if dbPath == "" {
		return nil, fmt.Errorf("missing db path")
	}
	args := codexSQLiteArgs(dbPath, workDirs, minCreatedUnix)
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "sqlite3", args...)
	out, err := cmd.Output()
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, err
	}
	var rows []CodexThreadRow
	for line := range bytes.SplitSeq(out, []byte{'\n'}) {
		fields := strings.Split(strings.TrimSuffix(string(line), "\r"), "\t")
		if len(fields) != 3 {
			continue
		}
		id, idErr := hex.DecodeString(fields[0])
		path, pathErr := hex.DecodeString(fields[1])
		ts, timeErr := strconv.ParseInt(fields[2], 10, 64)
		if idErr != nil || pathErr != nil || timeErr != nil || len(id) == 0 || len(path) == 0 {
			continue
		}
		rows = append(rows, CodexThreadRow{ID: string(id), RolloutPath: string(path), CreatedUnix: ts})
	}
	return rows, nil
}
