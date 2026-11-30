// Package browse turns one snapshot into a tree the UI can expand in place.
package browse

import (
	"fmt"
	"sort"
	"strings"

	"wintreecompare/internal/snapshot"
)

// Node is one row of the snapshot tree.
type Node struct {
	Path        string `json:"path"`
	Name        string `json:"name"`
	IsDir       bool   `json:"isDir"`
	HasChildren bool   `json:"hasChildren"`
	Size        int64  `json:"size"`
	Actual      int64  `json:"actual"` // -1 when the scan did not record it
	MTime       int64  `json:"mtime"`
	CTime       int64  `json:"ctime"`
	Tag         uint32 `json:"tag"`
}

// Session is one open snapshot being browsed.
type Session struct {
	r     *snapshot.Reader
	root  Node
	ids   map[string]uint32
	kids  map[string][]Node
	nodes map[string]Node
}

// Open opens a snapshot for browsing.
func Open(path string) (*Session, error) {
	r, err := snapshot.Open(path)
	if err != nil {
		return nil, err
	}
	entry, _ := r.Get(1)
	root := Node{
		Path:        "",
		Name:        r.Meta.Root,
		IsDir:       true,
		HasChildren: entry.FirstChild != 0,
		Size:        r.Meta.TotalSize,
		Actual:      -1,
		MTime:       entry.MTime,
		CTime:       entry.CTime,
		Tag:         entry.Tag,
	}
	if r.Meta.ActualRecorded {
		root.Actual = r.Meta.ActualTotal
	}
	s := &Session{
		r:     r,
		root:  root,
		ids:   map[string]uint32{"": 1},
		kids:  make(map[string][]Node),
		nodes: map[string]Node{"": root},
	}
	return s, nil
}

// Close releases the snapshot.
func (s *Session) Close() {
	if s.r != nil {
		s.r.Close()
	}
}

// Root is the volume row at the top of the tree.
func (s *Session) Root() Node { return s.root }

// Meta returns the snapshot's metadata.
func (s *Session) Meta() snapshot.Meta { return s.r.Meta }

// Children lists a directory's direct children, largest first.
func (s *Session) Children(rel string) ([]Node, error) {
	rel = strings.Trim(rel, `\`)
	if nodes, ok := s.kids[rel]; ok {
		return nodes, nil
	}
	id, ok := s.resolve(rel)
	if !ok {
		return nil, fmt.Errorf("目录不存在：%s", rel)
	}
	ids := s.r.Children(id)
	nodes := make([]Node, 0, len(ids))
	for _, cid := range ids {
		entry, ok := s.r.Get(cid)
		if !ok {
			continue
		}
		name, err := s.r.Name(cid)
		if err != nil || name == "" {
			continue
		}
		path := join(rel, name)
		n := Node{
			Path:        path,
			Name:        name,
			IsDir:       entry.IsDir(),
			HasChildren: entry.FirstChild != 0,
			Size:        entry.Size,
			Actual:      entry.Actual,
			MTime:       entry.MTime,
			CTime:       entry.CTime,
			Tag:         entry.Tag,
		}
		nodes = append(nodes, n)
		s.nodes[path] = n
		s.ids[path] = cid
	}
	sort.SliceStable(nodes, func(i, j int) bool {
		if nodes[i].Size != nodes[j].Size {
			return nodes[i].Size > nodes[j].Size
		}
		return strings.ToLower(nodes[i].Name) < strings.ToLower(nodes[j].Name)
	})
	s.kids[rel] = nodes
	return nodes, nil
}

// Node returns the row recorded for a path.
func (s *Session) Node(rel string) (Node, bool) {
	n, ok := s.nodes[strings.Trim(rel, `\`)]
	return n, ok
}

func (s *Session) resolve(rel string) (uint32, bool) {
	rel = strings.Trim(rel, `\`)
	if id, ok := s.ids[rel]; ok {
		return id, true
	}
	cur := ""
	id := uint32(1)
	for _, part := range strings.Split(rel, `\`) {
		cur = join(cur, part)
		if cid, ok := s.ids[cur]; ok {
			id = cid
			continue
		}
		found := uint32(0)
		for _, cid := range s.r.Children(id) {
			name, _ := s.r.Name(cid)
			if name == part {
				found = cid
				break
			}
		}
		if found == 0 {
			return 0, false
		}
		s.ids[cur] = found
		id = found
	}
	return id, true
}

func join(parent, name string) string {
	if parent == "" {
		return name
	}
	return parent + `\` + name
}
