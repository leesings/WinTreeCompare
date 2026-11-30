// Package diff compares two snapshots one directory at a time.
//
// Matching happens by name within a directory, which is how the tree is
// navigated: the UI asks for the children of "Windows", then of
// "Windows\\System32", and only those directories are read.
package diff

import (
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"

	"wintreecompare/internal/snapshot"
)

// Row is one entry of a compared directory.
type Row struct {
	Name        string `json:"name"`
	Path        string `json:"path"` // relative to the scanned root
	IsDir       bool   `json:"isDir"`
	OldSize     int64  `json:"oldSize"`
	NewSize     int64  `json:"newSize"`
	Delta       int64  `json:"delta"`
	Kind        string `json:"kind"` // added, removed, grew, shrank, unchanged
	HasChildren bool   `json:"hasChildren"`
	ShrinkBelow bool   `json:"shrinkBelow"`
	MTime       int64  `json:"mtime"`
	CTime       int64  `json:"ctime"`
	Link        bool   `json:"link"`
}

// Summary is the headline of a comparison.
type Summary struct {
	OldPath    string        `json:"oldPath"`
	NewPath    string        `json:"newPath"`
	Old        snapshot.Meta `json:"old"`
	New        snapshot.Meta `json:"new"`
	UseActual  bool          `json:"useActual"`
	TotalOld   int64         `json:"totalOld"`
	TotalNew   int64         `json:"totalNew"`
	TotalDelta int64         `json:"totalDelta"`
	FreeDelta  int64         `json:"freeDelta"`
}

// Session holds two open snapshots and their per-directory cache.
type Session struct {
	Old *snapshot.Reader
	New *snapshot.Reader

	oldPath string
	newPath string
	actual  bool
	// withShrink enables the lazy "any shrinking item below" index used by
	// the 变小 filter. It stays off otherwise so opening a comparison does
	// not walk either snapshot's whole tree.
	withShrink bool
	summary Summary

	mu      sync.Mutex
	dirIDs  map[string][2]uint32
	oldKids map[uint32][]childRef
	newKids map[uint32][]childRef
	shrink  map[[2]uint32]bool
}

type childRef struct {
	id   uint32
	name string
}

// Open opens a comparison. useActual picks allocated size on disk; it falls
// back to logical size when either snapshot lacks allocation data.
func Open(oldPath, newPath string, useActual bool, withShrink bool) (*Session, error) {
	oldR, err := snapshot.Open(oldPath)
	if err != nil {
		return nil, fmt.Errorf("打开基准快照失败：%w", err)
	}
	newR, err := snapshot.Open(newPath)
	if err != nil {
		oldR.Close()
		return nil, fmt.Errorf("打开当前快照失败：%w", err)
	}
	if !strings.EqualFold(normRoot(oldR.Meta.Root), normRoot(newR.Meta.Root)) {
		oldR.Close()
		newR.Close()
		return nil, fmt.Errorf("两份快照的扫描根不同：%s 与 %s", oldR.Meta.Root, newR.Meta.Root)
	}
	if _, ok := oldR.Get(1); !ok {
		oldR.Close()
		newR.Close()
		return nil, errors.New("基准快照没有根目录")
	}
	if _, ok := newR.Get(1); !ok {
		oldR.Close()
		newR.Close()
		return nil, errors.New("当前快照没有根目录")
	}

	s := &Session{
		Old:     oldR,
		New:     newR,
		oldPath: oldPath,
		newPath: newPath,
		actual:  useActual && oldR.Meta.ActualRecorded && newR.Meta.ActualRecorded,
		withShrink: withShrink,
		dirIDs:  map[string][2]uint32{"": {1, 1}},
		oldKids: make(map[uint32][]childRef),
		newKids: make(map[uint32][]childRef),
		shrink:  make(map[[2]uint32]bool),
	}
	s.summary = Summary{
		OldPath:   oldPath,
		NewPath:   newPath,
		Old:       oldR.Meta,
		New:       newR.Meta,
		UseActual: s.actual,
		TotalOld:  s.total(oldR, oldR.Meta),
		TotalNew:  s.total(newR, newR.Meta),
	}
	s.summary.TotalDelta = s.summary.TotalNew - s.summary.TotalOld
	s.summary.FreeDelta = newR.Meta.FreeSize - oldR.Meta.FreeSize
	return s, nil
}

func normRoot(s string) string {
	return strings.TrimRight(strings.ReplaceAll(s, "/", `\`), `\`)
}

func (s *Session) total(r *snapshot.Reader, m snapshot.Meta) int64 {
	if s.actual && m.ActualRecorded {
		return m.ActualTotal
	}
	return m.TotalSize
}

// Summary returns the totals of this comparison.
func (s *Session) Summary() Summary { return s.summary }

// UsingActual reports whether allocation sizes are in effect.
func (s *Session) UsingActual() bool { return s.actual }

// Close releases both snapshots.
func (s *Session) Close() {
	if s.Old != nil {
		s.Old.Close()
	}
	if s.New != nil {
		s.New.Close()
	}
}

// Children compares the direct children of a directory given by its relative
// path ("" is the root). Rows are sorted by absolute change, largest first.
func (s *Session) Children(rel string) ([]Row, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	rel = strings.Trim(rel, `\`)
	oldID, newID := s.resolve(rel)
	if oldID == 0 && newID == 0 {
		return nil, fmt.Errorf("目录在两份快照中都不存在：%s", rel)
	}

	oldMap := s.sideMap(s.Old, oldID, s.oldKids)
	newMap := s.sideMap(s.New, newID, s.newKids)

	names := make([]string, 0, len(oldMap)+len(newMap))
	seen := make(map[string]struct{}, len(oldMap)+len(newMap))
	for name := range oldMap {
		seen[name] = struct{}{}
		names = append(names, name)
	}
	for name := range newMap {
		if _, ok := seen[name]; !ok {
			names = append(names, name)
		}
	}

	rows := make([]Row, 0, len(names))
	for _, name := range names {
		o, hasOld := oldMap[name]
		n, hasNew := newMap[name]
		row := Row{Name: name, Path: join(rel, name)}

		var oldSize, newSize int64
		var oldIDChild, newIDChild uint32
		if hasOld {
			oldIDChild = o.id
			oldSize = s.sizeOf(s.Old, o.id)
			row.IsDir = o.entry.IsDir()
			row.Link = o.entry.IsLink()
			row.MTime = o.entry.MTime
			row.CTime = o.entry.CTime
			row.HasChildren = o.entry.FirstChild != 0
		}
		if hasNew {
			newIDChild = n.id
			newSize = s.sizeOf(s.New, n.id)
			row.IsDir = row.IsDir || n.entry.IsDir()
			row.Link = row.Link || n.entry.IsLink()
			if n.entry.MTime != 0 {
				row.MTime = n.entry.MTime
			}
			if n.entry.CTime != 0 {
				row.CTime = n.entry.CTime
			}
			row.HasChildren = row.HasChildren || n.entry.FirstChild != 0
		}

		switch {
		case !hasOld:
			row.Kind = "added"
		case !hasNew:
			row.Kind = "removed"
		case newSize > oldSize:
			row.Kind = "grew"
		case newSize < oldSize:
			row.Kind = "shrank"
		default:
			row.Kind = "unchanged"
		}
		row.OldSize = oldSize
		row.NewSize = newSize
		row.Delta = newSize - oldSize
		if row.IsDir && s.withShrink {
			row.ShrinkBelow = s.shrinkBelow(oldIDChild, newIDChild)
		}
		rows = append(rows, row)
	}

	sort.SliceStable(rows, func(i, j int) bool {
		di, dj := rows[i].Delta, rows[j].Delta
		if di < 0 {
			di = -di
		}
		if dj < 0 {
			dj = -dj
		}
		if di != dj {
			return di > dj
		}
		return strings.ToLower(rows[i].Name) < strings.ToLower(rows[j].Name)
	})
	return rows, nil
}

type kid struct {
	id    uint32
	entry snapshot.Entry
}

// shrinkBelow reports whether the subtree under a matching directory pair
// contains an item that became smaller, caching the answer per pair. It is
// computed lazily, only when the 变小 filter asks for it, so opening a
// comparison never walks either snapshot's whole tree.
func (s *Session) shrinkBelow(oldID, newID uint32) bool {
	key := [2]uint32{oldID, newID}
	if v, ok := s.shrink[key]; ok {
		return v
	}
	has := s.walkShrink(oldID, newID)
	s.shrink[key] = has
	return has
}

// walkShrink matches children by name and recurses into subdirectories. It
// keeps only per-directory name→id maps, not the heavier browsing caches, so
// its peak memory tracks the tree's depth rather than its size.
func (s *Session) walkShrink(oldID, newID uint32) bool {
	oldIdx := s.childIndex(s.Old, oldID)
	newIdx := s.childIndex(s.New, newID)

	has := false
	type pair struct{ oldID, newID uint32 }
	var dirs []pair
	for name, nid := range newIdx {
		oid, ok := oldIdx[name]
		if !ok {
			continue // added, so it only adds size
		}
		ne, _ := s.New.Get(nid)
		oe, _ := s.Old.Get(oid)
		if s.sizeOfEntry(ne) < s.sizeOfEntry(oe) {
			has = true
		}
		if ne.IsDir() || oe.IsDir() {
			dirs = append(dirs, pair{oid, nid})
		}
	}
	for name := range oldIdx {
		if _, ok := newIdx[name]; !ok {
			has = true // removed
		}
	}
	oldIdx, newIdx = nil, nil
	for _, d := range dirs {
		if s.shrinkBelow(d.oldID, d.newID) {
			has = true
		}
	}
	return has
}

// childIndex maps each child name of id to its snapshot id without caching.
func (s *Session) childIndex(r *snapshot.Reader, id uint32) map[string]uint32 {
	out := make(map[string]uint32, 16)
	if id == 0 {
		return out
	}
	for _, cid := range r.Children(id) {
		name, err := r.Name(cid)
		if err != nil || name == "" {
			continue
		}
		if _, ok := out[name]; !ok {
			out[name] = cid
		}
	}
	return out
}

func (s *Session) sizeOfEntry(e snapshot.Entry) int64 {
	if s.actual && e.Actual >= 0 {
		return e.Actual
	}
	return e.Size
}

func (s *Session) sideMap(r *snapshot.Reader, id uint32, cache map[uint32][]childRef) map[string]kid {
	out := make(map[string]kid, 16)
	if id == 0 {
		return out
	}
	kids, ok := cache[id]
	if !ok {
		ids := r.Children(id)
		kids = make([]childRef, 0, len(ids))
		for _, cid := range ids {
			name, err := r.Name(cid)
			if err != nil || name == "" {
				continue
			}
			kids = append(kids, childRef{id: cid, name: name})
		}
		cache[id] = kids
	}
	for _, c := range kids {
		e, ok := r.Get(c.id)
		if !ok {
			continue
		}
		if _, exists := out[c.name]; exists {
			continue
		}
		out[c.name] = kid{id: c.id, entry: e}
	}
	return out
}

func (s *Session) sizeOf(r *snapshot.Reader, id uint32) int64 {
	e, ok := r.Get(id)
	if !ok {
		return 0
	}
	if s.actual && e.Actual >= 0 {
		return e.Actual
	}
	return e.Size
}

func (s *Session) resolve(rel string) (uint32, uint32) {
	if ids, ok := s.dirIDs[rel]; ok {
		return ids[0], ids[1]
	}
	oldID, newID := uint32(1), uint32(1)
	cur := ""
	for _, part := range strings.Split(rel, `\`) {
		cur = join(cur, part)
		if ids, ok := s.dirIDs[cur]; ok {
			oldID, newID = ids[0], ids[1]
			continue
		}
		var o, n uint32
		if oldID != 0 {
			o = s.findChild(s.Old, oldID, part)
		}
		if newID != 0 {
			n = s.findChild(s.New, newID, part)
		}
		s.dirIDs[cur] = [2]uint32{o, n}
		oldID, newID = o, n
		if o == 0 && n == 0 {
			return 0, 0
		}
	}
	return oldID, newID
}

func (s *Session) findChild(r *snapshot.Reader, parent uint32, name string) uint32 {
	for _, id := range r.Children(parent) {
		n, err := r.Name(id)
		if err == nil && n == name {
			return id
		}
	}
	return 0
}

// Abs turns a path relative to the scan root into a full path.
func (s *Session) Abs(rel string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	root := strings.TrimRight(s.New.Meta.Root, `\`)
	rel = strings.Trim(rel, `\`)
	if rel == "" {
		return root + `\`
	}
	return root + `\` + rel
}

func join(parent, name string) string {
	if parent == "" {
		return name
	}
	return parent + `\` + name
}
