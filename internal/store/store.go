// Package store locates and lists snapshot files.
package store

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"wintreecompare/internal/snapshot"
)

// Dir is the per-user data directory.
func Dir() string {
	if base := os.Getenv("LOCALAPPDATA"); base != "" {
		return filepath.Join(base, "WinTreeCompare")
	}
	if base, err := os.UserConfigDir(); err == nil {
		return filepath.Join(base, "WinTreeCompare")
	}
	return filepath.Join(".", "WinTreeCompare")
}

// SnapshotsDir is where all snapshots live.
func SnapshotsDir() string { return filepath.Join(Dir(), "snapshots") }

// DriveDir is the snapshot folder of one drive, e.g. ...\snapshots\C.
func DriveDir(drive string) string {
	return filepath.Join(SnapshotsDir(), strings.ToUpper(strings.TrimSuffix(drive, ":")))
}

// Info describes one stored snapshot.
type Info struct {
	Path           string    `json:"path"`
	Name           string    `json:"name"`
	Drive          string    `json:"drive"`
	Root           string    `json:"root"`
	ScannedAt      time.Time `json:"scannedAt"`
	DurationMS     int64     `json:"durationMs"`
	FileCount      int64     `json:"fileCount"`
	DirCount       int64     `json:"dirCount"`
	TotalSize      int64     `json:"totalSize"`
	ActualTotal    int64     `json:"actualTotal"`
	ActualRecorded bool      `json:"actualRecorded"`
	FreeSize       int64     `json:"freeSize"`
	Elevated       bool      `json:"elevated"`
}

// List returns snapshots of a drive, newest first.
func List(drive string) ([]Info, error) {
	dir := DriveDir(drive)
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return []Info{}, nil
		}
		return nil, err
	}
	out := make([]Info, 0, len(entries))
	for _, de := range entries {
		if de.IsDir() || !strings.HasSuffix(strings.ToLower(de.Name()), snapshot.Ext()) {
			continue
		}
		path := filepath.Join(dir, de.Name())
		meta, err := snapshot.ReadMeta(path)
		if err != nil {
			continue
		}
		out = append(out, Info{
			Path:           path,
			Name:           de.Name(),
			Drive:          meta.Drive,
			Root:           meta.Root,
			ScannedAt:      meta.ScannedAt.Local(),
			DurationMS:     meta.DurationMS,
			FileCount:      meta.FileCount,
			DirCount:       meta.DirCount,
			TotalSize:      meta.TotalSize,
			ActualTotal:    meta.ActualTotal,
			ActualRecorded: meta.ActualRecorded,
			FreeSize:       meta.FreeSize,
			Elevated:       meta.Elevated,
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ScannedAt.After(out[j].ScannedAt) })
	return out, nil
}

// NewPath returns an unused snapshot path for a drive.
func NewPath(drive string, at time.Time) (string, error) {
	dir := DriveDir(drive)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	base := at.Format("2006-01-02_15-04-05")
	path := filepath.Join(dir, base+snapshot.Ext())
	for i := 2; ; i++ {
		if _, err := os.Stat(path); os.IsNotExist(err) {
			return path, nil
		}
		path = filepath.Join(dir, fmt.Sprintf("%s_%d%s", base, i, snapshot.Ext()))
	}
}

// InfoFor reads one snapshot's metadata into an Info.
func InfoFor(path string) (Info, error) {
	meta, err := snapshot.ReadMeta(path)
	if err != nil {
		return Info{}, err
	}
	return Info{
		Path:           path,
		Name:           filepath.Base(path),
		Drive:          meta.Drive,
		Root:           meta.Root,
		ScannedAt:      meta.ScannedAt.Local(),
		DurationMS:     meta.DurationMS,
		FileCount:      meta.FileCount,
		DirCount:       meta.DirCount,
		TotalSize:      meta.TotalSize,
		ActualTotal:    meta.ActualTotal,
		ActualRecorded: meta.ActualRecorded,
		FreeSize:       meta.FreeSize,
		Elevated:       meta.Elevated,
	}, nil
}

// ValidateDelete makes sure a path is a snapshot inside the app's data
// directory before the app deletes it.
func ValidateDelete(path string) error {
	abs, err := filepath.Abs(path)
	if err != nil {
		return err
	}
	root, err := filepath.Abs(SnapshotsDir())
	if err != nil {
		return err
	}
	rel, err := filepath.Rel(root, abs)
	if err != nil || strings.HasPrefix(rel, "..") {
		return fmt.Errorf("不是本程序的快照：%s", path)
	}
	if !strings.HasSuffix(strings.ToLower(abs), snapshot.Ext()) {
		return fmt.Errorf("不是本程序的快照：%s", path)
	}
	return nil
}
