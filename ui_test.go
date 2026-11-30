package main

import (
	"testing"

	"wintreecompare/internal/browse"
	"wintreecompare/internal/diff"
)

func TestSortCompareRows(t *testing.T) {
	a := newApp(nil)
	rows := []diff.Row{
		{Name: "b.txt", Delta: 5, MTime: 100, CTime: 10},
		{Name: "A", IsDir: true, Delta: -10, HasChildren: true, MTime: 300, CTime: 30},
		{Name: "c.txt", Delta: 1, MTime: 0, CTime: 0},
	}

	a.sortCmp = 0
	a.sortCompareRows(rows)
	if rows[0].Name != "A" || rows[1].Name != "b.txt" || rows[2].Name != "c.txt" {
		t.Fatalf("delta sort: %+v", namesOf(rows))
	}

	a.sortCmp = 2
	a.sortCompareRows(rows)
	if rows[0].Name != "A" || rows[1].Name != "b.txt" || rows[2].Name != "c.txt" {
		t.Fatalf("name sort: %+v", namesOf(rows))
	}

	a.sortCmp = 4
	a.sortCompareRows(rows)
	if rows[0].Name != "A" || rows[1].Name != "b.txt" || rows[2].Name != "c.txt" {
		t.Fatalf("mtime sort: %+v", namesOf(rows))
	}

	a.sortCmp = 5
	a.sortCompareRows(rows)
	if rows[0].Name != "b.txt" || rows[1].Name != "A" || rows[2].Name != "c.txt" {
		t.Fatalf("oldest sort: %+v", namesOf(rows))
	}
}

func TestSortBrowseNodes(t *testing.T) {
	a := newApp(nil)
	nodes := []browse.Node{
		{Name: "small", Size: 10, Actual: -1, MTime: 5},
		{Name: "Folder", IsDir: true, HasChildren: true, Size: 100, Actual: -1, MTime: 1},
		{Name: "big", Size: 50, Actual: -1, MTime: 0},
	}
	a.sortBr = 0
	a.sortBrowseNodes(nodes)
	if nodes[0].Name != "Folder" || nodes[1].Name != "big" || nodes[2].Name != "small" {
		t.Fatalf("size sort: %+v", nodeNames(nodes))
	}
	a.sortBr = 2
	a.sortBrowseNodes(nodes)
	if nodes[0].Name != "Folder" {
		t.Fatalf("name sort dirs first: %+v", nodeNames(nodes))
	}
}

func TestIsRemovedChecksAncestors(t *testing.T) {
	a := newApp(nil)
	a.markRemoved(`Windows\Temp\junk`)
	if !a.isRemoved(`Windows\Temp\junk`) || !	a.isRemoved(`Windows\Temp\junk\a.log`) {
		t.Fatal("removed path or its descendant not hidden")
	}
	if a.isRemoved(`Windows\System32`) {
		t.Fatal("unrelated path hidden")
	}
}

func TestShowInTreeFiltersFolders(t *testing.T) {
	a := newApp(nil)
	grewDir := diff.Row{Name: "grown", IsDir: true, Kind: "grew", Delta: 5 << 20, HasChildren: true}
	sameDir := diff.Row{Name: "same", IsDir: true, Kind: "unchanged", HasChildren: true}
	addedDir := diff.Row{Name: "new", IsDir: true, Kind: "added", Delta: 3 << 20, HasChildren: true}
	shrinkParent := diff.Row{Name: "parent", IsDir: true, Kind: "grew", Delta: 7 << 20, ShrinkBelow: true, HasChildren: true}
	shrinkDir := diff.Row{Name: "shrunk", IsDir: true, Kind: "shrank", Delta: -(1 << 20), HasChildren: true}
	grewFile := diff.Row{Name: "a.txt", Kind: "grew", Delta: 1}
	removedFile := diff.Row{Name: "b.txt", Kind: "removed", Delta: -(2 << 20)}

	a.filter = 1
	if !a.showInTree(grewDir) || !a.showInTree(grewFile) || !a.showInTree(addedDir) {
		t.Fatal("变大 should keep rows that grew or were added")
	}
	if a.showInTree(sameDir) || a.showInTree(removedFile) {
		t.Fatal("变大 should hide unchanged and removed rows")
	}

	a.filter = 2
	// Only shrunk items and the folders on their way down stay.
	if !a.showInTree(shrinkParent) || !a.showInTree(shrinkDir) {
		t.Fatal("变小 should keep shrunk folders and their parent chain")
	}
	if a.showInTree(grewDir) || a.showInTree(addedDir) || a.showInTree(sameDir) {
		t.Fatal("变小 should hide folders without a shrunk item below")
	}
	if !a.showInTree(removedFile) {
		t.Fatal("变小 should keep shrunk files")
	}
	if a.showInTree(grewFile) {
		t.Fatal("变小 should hide grown files")
	}

	a.filter = 0
	a.threshold = 1 // ≥ 1 MB
	if a.showInTree(grewFile) {
		t.Fatal("minimum change should hide small rows")
	}
	if !a.showInTree(grewDir) {
		t.Fatal("minimum change should keep large folders")
	}
}

func namesOf(rows []diff.Row) []string {
	out := make([]string, len(rows))
	for i, r := range rows {
		out[i] = r.Name
	}
	return out
}

func nodeNames(nodes []browse.Node) []string {
	out := make([]string, len(nodes))
	for i, n := range nodes {
		out[i] = n.Name
	}
	return out
}
