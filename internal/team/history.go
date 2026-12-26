package team

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/smarticen/rex-ade/internal/atomicfile"
	"github.com/smarticen/rex-ade/internal/config"
	"github.com/smarticen/rex-ade/internal/state"
)

// SnapshotKey retains existing project and session history. External files
// need their full path as identity: two unrelated files can both be team.md.
func SnapshotKey(paths config.Paths, file string) string {
	path, err := filepath.Abs(file)
	if err != nil {
		path = filepath.Clean(file)
	}
	dir, err := filepath.Abs(paths.TeamsDir)
	if err != nil {
		dir = filepath.Clean(paths.TeamsDir)
	}
	if filepath.Dir(path) == dir {
		return config.SanitizeSlug(strings.TrimSuffix(filepath.Base(file), ".md"))
	}
	return fmt.Sprintf("file-%x", sha256.Sum256([]byte(path)))
}

func snapshotDir(paths config.Paths, key string) (string, error) {
	if !validKey(key) {
		return "", fmt.Errorf("invalid team history key %q", key)
	}
	return filepath.Join(paths.SnapshotsDir, key), nil
}

func lockHistory(paths config.Paths, key string) (func(), error) {
	dir, err := snapshotDir(paths, key)
	if err != nil {
		return nil, err
	}
	if err := paths.EnsureDirs(); err != nil {
		return nil, err
	}
	return state.LockOperation(dir, "history")
}

// SaveWithSnapshot replaces the complete document. Call UpdateWithSnapshot
// for read-modify-write operations such as adding or removing a teammate.
func SaveWithSnapshot(paths config.Paths, projectKey, teamFile string, t *Team) error {
	if t == nil {
		return fmt.Errorf("missing team")
	}
	return UpdateWithSnapshot(paths, projectKey, teamFile, func() (*Team, error) { return t, nil })
}

// UpdateWithSnapshot serializes the read, edit and commit across CLI processes.
// Returning a nil team skips the write, e.g. after a validation failure.
func UpdateWithSnapshot(paths config.Paths, projectKey, teamFile string, update func() (*Team, error)) error {
	unlock, err := lockHistory(paths, projectKey)
	if err != nil {
		return err
	}
	defer unlock()
	before, err := os.ReadFile(teamFile)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	existed := err == nil
	next, err := update()
	if err != nil || next == nil {
		return err
	}
	data := []byte(next.Render())
	if bytes.Equal(data, before) {
		return nil
	}

	// An external text editor does not hold our lock.
	current, err := os.ReadFile(teamFile)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	if existed != (err == nil) || !bytes.Equal(before, current) {
		return fmt.Errorf("team file changed during update: %s", teamFile)
	}
	var saved string
	if existed {
		saved, err = record(paths, projectKey, before)
		if err != nil {
			return err
		}
	}
	if err := atomicfile.Replace(teamFile, data); err != nil {
		if saved != "" {
			_ = os.Remove(saved)
		}
		return err
	}
	return nil
}

// RecordSnapshot records the exact revision that passed validation. Reading
// and validating a hand-authored file must not rewrite it or touch its mtime.
func RecordSnapshot(paths config.Paths, projectKey, teamFile string, t *Team) error {
	unlock, err := lockHistory(paths, projectKey)
	if err != nil {
		return err
	}
	defer unlock()
	data, err := os.ReadFile(teamFile)
	if err != nil {
		return err
	}
	if t == nil || string(data) != t.Render() {
		return fmt.Errorf("team file changed during validation: %s", teamFile)
	}
	_, err = record(paths, projectKey, data)
	return err
}

// Only distinct revisions enter the undo stack. Under the history lock the
// timestamp stays ordered even when a clock repeats or moves backwards.
func record(paths config.Paths, key string, data []byte) (string, error) {
	files, err := ListSnapshots(paths, key)
	if err != nil {
		return "", err
	}
	stamp := time.Now().UnixNano()
	if len(files) > 0 {
		last, err := os.ReadFile(files[0])
		if err != nil {
			return "", err
		}
		if bytes.Equal(data, last) {
			return "", nil
		}
		if previous, err := strconv.ParseInt(strings.TrimSuffix(filepath.Base(files[0]), ".md"), 10, 64); err == nil && stamp <= previous {
			stamp = previous + 1
		}
	}
	dir, err := snapshotDir(paths, key)
	if err != nil {
		return "", err
	}
	name := filepath.Join(dir, fmt.Sprintf("%d.md", stamp))
	return name, atomicfile.Replace(name, data)
}

// ListSnapshots returns snapshot file paths for a project sorted newest-first.
func ListSnapshots(paths config.Paths, projectKey string) ([]string, error) {
	dir, err := snapshotDir(paths, projectKey)
	if err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(dir)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var files []string
	for _, entry := range entries {
		if entry.Type().IsRegular() && strings.HasSuffix(entry.Name(), ".md") {
			files = append(files, filepath.Join(dir, entry.Name()))
		}
	}
	sort.Sort(sort.Reverse(sort.StringSlice(files)))
	return files, nil
}

// Undo skips any snapshots identical to the current version. Consume history
// only after the previous distinct version is safely installed.
func Undo(paths config.Paths, projectKey, teamFile string) (string, error) {
	unlock, err := lockHistory(paths, projectKey)
	if err != nil {
		return "", err
	}
	defer unlock()
	files, err := ListSnapshots(paths, projectKey)
	if err != nil {
		return "", err
	}
	current, err := os.ReadFile(teamFile)
	if err != nil && !os.IsNotExist(err) {
		return "", err
	}
	exists := err == nil
	for i, path := range files {
		data, err := os.ReadFile(path)
		if err != nil {
			return "", err
		}
		if exists && bytes.Equal(data, current) {
			continue
		}
		if err := atomicfile.Replace(teamFile, data); err != nil {
			return "", err
		}
		for _, used := range files[:i+1] {
			if err := os.Remove(used); err != nil {
				return path, fmt.Errorf("restored %s but could not remove snapshot: %w", teamFile, err)
			}
		}
		return path, nil
	}
	return "", fmt.Errorf("no earlier snapshots available for project %s", projectKey)
}
