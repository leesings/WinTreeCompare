package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime/debug"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"

	"wintreecompare/internal/browse"
	"wintreecompare/internal/diff"
	"wintreecompare/internal/ntfs"
	"wintreecompare/internal/snapshot"
	"wintreecompare/internal/store"
)

// ScanProgress is one step of a running scan.
type ScanProgress struct {
	Phase   string `json:"phase"`
	Message string `json:"message"`
	Percent int    `json:"percent"`
	Done    int64  `json:"done"`
	Total   int64  `json:"total"`
	Active  bool   `json:"active"`
}

// Info describes the running app.
type Info struct {
	Version  string `json:"version"`
	DataDir  string `json:"dataDir"`
	Elevated bool   `json:"elevated"`
}

// Service is the data layer the view calls.
type Service struct {
	mu       sync.Mutex
	session  *diff.Session
	browsing *browse.Session
	scanning atomic.Bool
}

// NewService creates the service.
func NewService() *Service { return &Service{} }

// Info returns app paths and privileges.
func (s *Service) Info() Info {
	return Info{
		Version:  "0.1.0",
		DataDir:  store.Dir(),
		Elevated: ntfs.IsElevated(),
	}
}

// Volumes lists mounted NTFS volumes.
func (s *Service) Volumes() []ntfs.Volume {
	return ntfs.Volumes()
}

// Snapshots lists the snapshots of a drive, newest first.
func (s *Service) Snapshots(drive string) ([]store.Info, error) {
	return store.List(normalizeDrive(drive))
}

// Scan reads the MFT of a drive and saves a snapshot. progress, when set,
// receives updates while the scan runs.
func (s *Service) Scan(ctx context.Context, drive string, progress func(ScanProgress)) (store.Info, error) {
	drive = normalizeDrive(drive)
	if drive == "" {
		return store.Info{}, errors.New("请选择一个盘符")
	}
	return s.runScan(ctx, drive, func(dest string) (snapshot.Meta, error) {
		return ntfs.Scan(drive, dest, scanOptions(ctx, progress))
	})
}

// ScanDir reads the MFT of the volume holding dir and saves a snapshot of
// dir's subtree. progress, when set, receives updates while the scan runs.
func (s *Service) ScanDir(ctx context.Context, dir string, progress func(ScanProgress)) (store.Info, error) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return store.Info{}, err
	}
	st, err := os.Stat(abs)
	if err != nil {
		return store.Info{}, err
	}
	if !st.IsDir() {
		return store.Info{}, fmt.Errorf("不是目录：%s", abs)
	}
	volName := filepath.VolumeName(abs)
	drive := normalizeDrive(strings.TrimSuffix(volName, ":"))
	if drive == "" {
		return store.Info{}, fmt.Errorf("目录不从属于本地卷：%s", abs)
	}
	return s.runScan(ctx, drive, func(dest string) (snapshot.Meta, error) {
		return ntfs.ScanDir(abs, dest, scanOptions(ctx, progress))
	})
}

func (s *Service) runScan(ctx context.Context, drive string, scan func(dest string) (snapshot.Meta, error)) (store.Info, error) {
	if !s.scanning.CompareAndSwap(false, true) {
		return store.Info{}, errors.New("已有扫描正在进行")
	}
	defer func() {
		s.scanning.Store(false)
		// A scan builds several large tables on the heap (one slot, edge and
		// directory entry per record). Once it is done those are garbage, but
		// Go keeps the freed heap for reuse; hand it back to the OS so the
		// process does not keep the scan's peak resident size afterwards.
		debug.FreeOSMemory()
	}()

	if !ntfs.IsElevated() {
		return store.Info{}, errors.New("读取 $MFT 需要管理员权限，请以管理员身份重新运行程序")
	}

	path, err := store.NewPath(drive, time.Now())
	if err != nil {
		return store.Info{}, err
	}

	meta, err := scan(path)
	if err != nil {
		_ = os.Remove(path)
		_ = os.Remove(path + ".tmp")
		if ctx.Err() != nil {
			return store.Info{}, errors.New("扫描已取消")
		}
		return store.Info{}, err
	}
	if ctx.Err() != nil {
		_ = os.Remove(path)
		return store.Info{}, errors.New("扫描已取消")
	}

	info, err := store.InfoFor(path)
	if err != nil {
		return store.Info{}, err
	}
	if info.TotalSize == 0 && meta.TotalSize > 0 {
		info.TotalSize = meta.TotalSize
	}
	return info, nil
}

func scanOptions(ctx context.Context, progress func(ScanProgress)) ntfs.Options {
	return ntfs.Options{
		Progress: func(p ntfs.Progress) {
			if progress != nil {
				progress(ScanProgress{
					Phase:   p.Phase,
					Message: p.Message,
					Percent: p.Percent,
					Done:    p.Done,
					Total:   p.Total,
					Active:  p.Phase != "done",
				})
			}
		},
		Canceled: func() bool { return ctx.Err() != nil },
	}
}

// CompareRoot opens a comparison and returns its summary and the root rows.
func (s *Service) CompareRoot(ctx context.Context, oldPath, newPath string, useActual bool, withShrink bool) (diff.Summary, []diff.Row, error) {
	if err := ctx.Err(); err != nil {
		return diff.Summary{}, nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.session != nil {
		s.session.Close()
		s.session = nil
	}
	if s.browsing != nil {
		s.browsing.Close()
		s.browsing = nil
	}
	session, err := diff.Open(oldPath, newPath, useActual, withShrink)
	if err != nil {
		return diff.Summary{}, nil, err
	}
	rows, err := session.Children("")
	if err != nil {
		session.Close()
		return diff.Summary{}, nil, err
	}
	s.session = session
	return session.Summary(), rows, nil
}

// Children compares the direct children of a directory in the current session.
func (s *Service) Children(ctx context.Context, rel string) ([]diff.Row, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.session == nil {
		return nil, errors.New("请先对比两份快照")
	}
	return s.session.Children(rel)
}

// CloseSession releases the open comparison.
func (s *Service) CloseSession() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.session != nil {
		s.session.Close()
		s.session = nil
	}
}

// OpenBrowse opens one snapshot for an expandable tree.
func (s *Service) OpenBrowse(ctx context.Context, path string) (browse.Node, error) {
	if err := ctx.Err(); err != nil {
		return browse.Node{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.session != nil {
		s.session.Close()
		s.session = nil
	}
	if s.browsing != nil {
		s.browsing.Close()
		s.browsing = nil
	}
	sess, err := browse.Open(path)
	if err != nil {
		return browse.Node{}, err
	}
	s.browsing = sess
	return sess.Root(), nil
}

// BrowseChildren lists a directory of the snapshot opened by OpenBrowse.
func (s *Service) BrowseChildren(ctx context.Context, rel string) ([]browse.Node, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.browsing == nil {
		return nil, errors.New("请先打开一份快照")
	}
	return s.browsing.Children(rel)
}

// BrowseMeta returns the metadata of the snapshot opened for browsing.
func (s *Service) BrowseMeta() snapshot.Meta {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.browsing == nil {
		return snapshot.Meta{}
	}
	return s.browsing.Meta()
}

// CloseBrowse releases the snapshot being browsed.
func (s *Service) CloseBrowse() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.browsing != nil {
		s.browsing.Close()
		s.browsing = nil
	}
}

// PathOf turns a path relative to the open snapshot's root into a full path,
// refusing anything outside that root.
func (s *Service) PathOf(rel string) (string, error) {
	s.mu.Lock()
	root := ""
	switch {
	case s.session != nil:
		root = s.session.New.Meta.Root
	case s.browsing != nil:
		root = s.browsing.Meta().Root
	}
	s.mu.Unlock()
	if root == "" {
		return "", errors.New("请先打开快照")
	}
	return underRoot(root, rel)
}

func underRoot(root, rel string) (string, error) {
	rootClean := filepath.Clean(root)
	rel = strings.Trim(rel, `\`)
	abs := rootClean
	if rel != "" {
		abs = filepath.Join(rootClean, rel)
	}
	check, err := filepath.Rel(rootClean, abs)
	if err != nil || check == ".." || strings.HasPrefix(check, `..\`) {
		return "", errors.New("路径不在快照根目录内")
	}
	return abs, nil
}

// Reveal opens a path from the open snapshot or comparison in Explorer.
func (s *Service) Reveal(ctx context.Context, rel string) error {
	abs, err := s.PathOf(rel)
	if err != nil {
		return err
	}
	st, err := os.Stat(abs)
	if err != nil {
		return err
	}
	if st.IsDir() {
		return mygo.Shell.OpenPath(abs)
	}
	mygo.Shell.ShowItemInFolder(abs)
	return nil
}

// Trash moves a path from the open snapshot to the recycle bin.
func (s *Service) Trash(ctx context.Context, rel string) error {
	if strings.Trim(rel, `\`) == "" {
		return errors.New("不能操作根目录")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	abs, err := s.PathOf(rel)
	if err != nil {
		return err
	}
	return mygo.Shell.TrashItem(abs)
}

// DeletePath permanently deletes a path from the open snapshot. A directory
// is removed with everything in it; a link itself, not its target.
func (s *Service) DeletePath(ctx context.Context, rel string) error {
	if strings.Trim(rel, `\`) == "" {
		return errors.New("不能操作根目录")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	abs, err := s.PathOf(rel)
	if err != nil {
		return err
	}
	st, err := os.Lstat(abs)
	if err != nil {
		return err
	}
	if st.IsDir() && st.Mode()&os.ModeSymlink == 0 {
		return os.RemoveAll(abs)
	}
	return os.Remove(abs)
}

// DeleteSnapshot removes one snapshot file.
func (s *Service) DeleteSnapshot(ctx context.Context, path string) error {
	if err := store.ValidateDelete(path); err != nil {
		return err
	}
	s.CloseSession()
	s.CloseBrowse()
	return os.Remove(path)
}

// OpenDataDir opens the folder that holds snapshots.
func (s *Service) OpenDataDir(ctx context.Context) error {
	dir := store.Dir()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	return mygo.Shell.OpenPath(dir)
}

func normalizeDrive(drive string) string {
	d := strings.ToUpper(strings.TrimSpace(drive))
	d = strings.TrimSuffix(d, ":")
	d = strings.TrimSuffix(d, `\`)
	if len(d) != 1 || d[0] < 'A' || d[0] > 'Z' {
		return ""
	}
	return d
}
