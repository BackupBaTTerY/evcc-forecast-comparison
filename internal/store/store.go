// Package store reads and writes snapshot files.
//
// Layout: <dir>/snapshots/<YYYY-MM-DD>/<HHMM>/<provider>.json, times in UTC.
package store

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"forecast-comparison/internal/model"
)

// Write stores one snapshot and returns its path.
func Write(dir string, s *model.Snapshot) (string, error) {
	run := s.Run.UTC()
	folder := filepath.Join(dir, "snapshots", run.Format("2006-01-02"), run.Format("1504"))
	if err := os.MkdirAll(folder, 0o755); err != nil {
		return "", err
	}

	b, err := json.Marshal(s)
	if err != nil {
		return "", err
	}

	file := filepath.Join(folder, s.Provider+".json")
	return file, WriteFile(file, append(b, '\n'))
}

// WriteFile writes to a temporary file first and then renames it.
func WriteFile(file string, b []byte) error {
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		return err
	}
	tmp := file + ".tmp"
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, file)
}

// Load reads all snapshots below dir, oldest first.
func Load(dir string) ([]*model.Snapshot, error) {
	var res []*model.Snapshot

	root := filepath.Join(dir, "snapshots")
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				return nil
			}
			return err
		}
		if d.IsDir() || !strings.HasSuffix(path, ".json") {
			return nil
		}

		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		var s model.Snapshot
		if err := json.Unmarshal(b, &s); err != nil {
			return errors.New(path + ": " + err.Error())
		}
		res = append(res, &s)
		return nil
	})
	if err != nil {
		return nil, err
	}

	sort.SliceStable(res, func(i, j int) bool { return res[i].Run.Before(res[j].Run) })
	return res, nil
}

// RunTime returns the run id for a fetch started at t: the minute, in UTC.
func RunTime(t time.Time) time.Time {
	return t.UTC().Truncate(time.Minute)
}
