package diff

import (
	"path/filepath"
	"testing"
	"time"

	"wintreecompare/internal/snapshot"
)

func writeSnap(t *testing.T, path string, entries []snapshot.Entry, total int64) {
	t.Helper()
	meta := snapshot.Meta{
		Drive:          "C",
		Root:           `C:\`,
		ScannedAt:      time.Date(2026, 11, 27, 10, 0, 0, 0, time.UTC),
		FileCount:      2,
		DirCount:       2,
		TotalSize:      total,
		ActualTotal:    total,
		ActualRecorded: true,
	}
	if err := snapshot.Write(path, meta, entries); err != nil {
		t.Fatal(err)
	}
}

func TestCompareChildren(t *testing.T) {
	dir := t.TempDir()
	oldPath := filepath.Join(dir, "old.wtc")
	newPath := filepath.Join(dir, "new.wtc")

	writeSnap(t, oldPath, []snapshot.Entry{
		{Name: "", Flags: snapshot.FlagDirectory, FirstChild: 2, Size: 300, Actual: 300},
		{Name: "Windows", Flags: snapshot.FlagDirectory, Parent: 1, FirstChild: 3, Size: 300, Actual: 300},
		{Name: "a.dll", Parent: 2, NextSibling: 4, Size: 100, Actual: 100},
		{Name: "b.dll", Parent: 2, Size: 200, Actual: 200},
	}, 300)

	writeSnap(t, newPath, []snapshot.Entry{
		{Name: "", Flags: snapshot.FlagDirectory, FirstChild: 2, Size: 400, Actual: 400},
		{Name: "Windows", Flags: snapshot.FlagDirectory, Parent: 1, FirstChild: 3, NextSibling: 5, Size: 350, Actual: 350},
		{Name: "a.dll", Parent: 2, NextSibling: 4, Size: 150, Actual: 150},
		{Name: "b.dll", Parent: 2, Size: 200, Actual: 200},
		{Name: "c.log", Parent: 1, Size: 50, Actual: 50},
	}, 400)

	s, err := Open(oldPath, newPath, true, false)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	sum := s.Summary()
	if sum.TotalDelta != 100 || sum.TotalNew != 400 {
		t.Fatalf("summary = %+v", sum)
	}

	rows, err := s.Children("")
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 2 {
		t.Fatalf("rows = %d", len(rows))
	}
	// c.log (+50) and Windows (+50) tie; the name breaks the tie.
	if rows[0].Name != "c.log" || rows[0].Kind != "added" || rows[0].Delta != 50 {
		t.Fatalf("row0 = %+v", rows[0])
	}
	if rows[1].Name != "Windows" || rows[1].Kind != "grew" || rows[1].Delta != 50 || !rows[1].HasChildren {
		t.Fatalf("row1 = %+v", rows[1])
	}

	sub, err := s.Children("Windows")
	if err != nil {
		t.Fatal(err)
	}
	if len(sub) != 2 || sub[0].Name != "a.dll" || sub[0].Delta != 50 {
		t.Fatalf("sub = %+v", sub)
	}
	if got := s.Abs(`Windows\a.dll`); got != `C:\Windows\a.dll` {
		t.Fatalf("abs = %q", got)
	}
}

func TestShrinkBelowFollowsParentChain(t *testing.T) {
	dir := t.TempDir()
	oldPath := filepath.Join(dir, "old.wtc")
	newPath := filepath.Join(dir, "new.wtc")

	writeSnap(t, oldPath, []snapshot.Entry{
		{Name: "", Flags: snapshot.FlagDirectory, FirstChild: 2, Size: 210, Actual: 210},
		{Name: "Mixed", Flags: snapshot.FlagDirectory, Parent: 1, FirstChild: 3, NextSibling: 6, Size: 200, Actual: 200},
		{Name: "big.bin", Parent: 2, NextSibling: 4, Size: 100, Actual: 100},
		{Name: "cut.bin", Parent: 2, Size: 100, Actual: 100},
		{Name: "Other", Flags: snapshot.FlagDirectory, Parent: 1, FirstChild: 7, Size: 10, Actual: 10},
		{Name: "o.bin", Parent: 6, Size: 10, Actual: 10},
	}, 210)
	writeSnap(t, newPath, []snapshot.Entry{
		{Name: "", Flags: snapshot.FlagDirectory, FirstChild: 2, Size: 230, Actual: 230},
		{Name: "Mixed", Flags: snapshot.FlagDirectory, Parent: 1, FirstChild: 3, NextSibling: 6, Size: 220, Actual: 220},
		{Name: "big.bin", Parent: 2, NextSibling: 4, Size: 200, Actual: 200},
		{Name: "cut.bin", Parent: 2, Size: 20, Actual: 20},
		{Name: "Other", Flags: snapshot.FlagDirectory, Parent: 1, FirstChild: 7, Size: 10, Actual: 10},
		{Name: "o.bin", Parent: 6, Size: 10, Actual: 10},
	}, 230)

	s, err := Open(oldPath, newPath, true, true)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	rows, err := s.Children("")
	if err != nil {
		t.Fatal(err)
	}
	var mixed, other Row
	for _, r := range rows {
		switch r.Name {
		case "Mixed":
			mixed = r
		case "Other":
			other = r
		}
	}
	if mixed.Delta != 20 || !mixed.ShrinkBelow {
		t.Fatalf("mixed = %+v", mixed)
	}
	if other.Delta != 0 || other.ShrinkBelow {
		t.Fatalf("other = %+v", other)
	}

	sub, err := s.Children("Mixed")
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range sub {
		switch r.Name {
		case "big.bin":
			if r.Delta != 100 {
				t.Fatalf("big = %+v", r)
			}
		case "cut.bin":
			if r.Delta != -80 {
				t.Fatalf("cut = %+v", r)
			}
		}
	}
}

func TestOpenRejectsDifferentRoots(t *testing.T) {
	dir := t.TempDir()
	a := filepath.Join(dir, "a.wtc")
	b := filepath.Join(dir, "b.wtc")
	writeSnap(t, a, []snapshot.Entry{{Name: "", Flags: snapshot.FlagDirectory}}, 0)
	meta := snapshot.Meta{Drive: "D", Root: `D:\`, ScannedAt: time.Now()}
	if err := snapshot.Write(b, meta, []snapshot.Entry{{Name: "", Flags: snapshot.FlagDirectory}}); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(a, b, false, false); err == nil {
		t.Fatal("expected a root mismatch")
	}
}
