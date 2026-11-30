package browse

import (
	"path/filepath"
	"testing"
	"time"

	"wintreecompare/internal/snapshot"
)

func TestBrowseChildren(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "c.wtc")
	entries := []snapshot.Entry{
		{Name: "", Flags: snapshot.FlagDirectory, FirstChild: 2, Size: 300},
		{Name: "Windows", Flags: snapshot.FlagDirectory, Parent: 1, FirstChild: 3, NextSibling: 5, Size: 250},
		{Name: "a.dll", Parent: 2, NextSibling: 4, Size: 150},
		{Name: "b.dll", Parent: 2, Size: 100},
		{Name: "Temp", Flags: snapshot.FlagDirectory, Parent: 1, Size: 50},
	}
	meta := snapshot.Meta{
		Drive: "C", Root: `C:\`, ScannedAt: time.Now(),
		FileCount: 2, DirCount: 2, TotalSize: 300, ActualRecorded: false,
	}
	if err := snapshot.Write(path, meta, entries); err != nil {
		t.Fatal(err)
	}

	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	root := s.Root()
	if root.Name != `C:\` || root.Size != 300 || !root.IsDir || !root.HasChildren {
		t.Fatalf("root = %+v", root)
	}

	top, err := s.Children("")
	if err != nil {
		t.Fatal(err)
	}
	if len(top) != 2 || top[0].Name != "Windows" || top[1].Name != "Temp" {
		t.Fatalf("top = %+v", top)
	}
	if !top[0].HasChildren || top[1].HasChildren {
		t.Fatalf("children flags = %+v", top)
	}

	kids, err := s.Children(`Windows`)
	if err != nil {
		t.Fatal(err)
	}
	if len(kids) != 2 || kids[0].Name != "a.dll" || kids[1].Name != "b.dll" {
		t.Fatalf("kids = %+v", kids)
	}
	if n, ok := s.Node(`Windows\a.dll`); !ok || n.Size != 150 {
		t.Fatalf("node = %+v %v", n, ok)
	}
}
