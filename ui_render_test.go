package main

import (
	"fmt"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"wintreecompare/internal/browse"
	"wintreecompare/internal/diff"
	"wintreecompare/internal/ntfs"
	"wintreecompare/internal/snapshot"
	"wintreecompare/internal/store"
)

func renderTo(t *testing.T, a *App, name string) {
	t.Helper()
	img := ui.Render(a.view, 1320, 860, 1)
	path := filepath.Join("build", name)
	if err := os.MkdirAll("build", 0o755); err != nil {
		t.Fatal(err)
	}
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, img); err != nil {
		t.Fatal(err)
	}
	t.Log(path)
}

func TestRenderEmpty(t *testing.T) {
	a := newApp(NewService())
	a.info = Info{Elevated: false}
	tt := ui.NewTester(a.view, 1320, 860)
	if !tt.HasText("还没有快照") {
		t.Fatalf("texts %q", tt.Texts())
	}
	renderTo(t, a, "ui-empty.png")
}

func TestRenderCompare(t *testing.T) {
	a := newApp(NewService())
	a.info = Info{Elevated: true}
	a.volumes = []ntfs.Volume{{Letter: "C", Label: "System", TotalBytes: 1 << 40, FreeBytes: 1 << 38}}
	a.drive = "C"
	a.driveChoice = "C: System"
	now := time.Date(2026, 11, 27, 10, 53, 0, 0, time.Local)
	a.snapshots = []store.Info{
		{Path: `x\new.wtc`, ScannedAt: now, FileCount: 1234567, DirCount: 98765, TotalSize: 412 << 30, FreeSize: 120 << 30, ActualRecorded: true, ActualTotal: 400 << 30},
		{Path: `x\old.wtc`, ScannedAt: now.Add(-24 * time.Hour), FileCount: 1200000, DirCount: 90000, TotalSize: 380 << 30, FreeSize: 152 << 30, ActualRecorded: true, ActualTotal: 370 << 30},
	}
	a.currentPath = `x\new.wtc`
	a.basePath = `x\old.wtc`
	a.mode = 0 // this test exercises the compare view
	sum := diff.Summary{
		OldPath: a.basePath, NewPath: a.currentPath,
		Old:       snapshot.Meta{FileCount: 1200000, DirCount: 90000, TotalSize: 380 << 30, DurationMS: 12400},
		New:       snapshot.Meta{FileCount: 1234567, DirCount: 98765, TotalSize: 412 << 30, DurationMS: 13800},
		UseActual: true, TotalOld: 380 << 30, TotalNew: 412 << 30, TotalDelta: 32 << 30, FreeDelta: -32 << 30,
	}
	a.summary = &sum
	rows := []diff.Row{
		{Name: "Windows", Path: `Windows`, IsDir: true, OldSize: 80 << 30, NewSize: 96 << 30, Delta: 16 << 30, Kind: "grew", HasChildren: true, MTime: now.Add(-2 * time.Hour).Unix(), CTime: now.AddDate(-1, 0, 0).Unix()},
		{Name: "Users", Path: `Users`, IsDir: true, OldSize: 120 << 30, NewSize: 130 << 30, Delta: 10 << 30, Kind: "grew", HasChildren: true, MTime: now.Add(-26 * time.Hour).Unix(), CTime: now.AddDate(-2, 0, 0).Unix()},
		{Name: "hiberfil.sys", Path: `hiberfil.sys`, OldSize: 6 << 30, NewSize: 8 << 30, Delta: 2 << 30, Kind: "grew", MTime: now.Add(-5 * time.Hour).Unix(), CTime: now.AddDate(-1, -1, 0).Unix()},
		{Name: "pagefile.sys", Path: `pagefile.sys`, OldSize: 8 << 30, NewSize: 8 << 30, Kind: "unchanged", MTime: now.Add(-3 * time.Hour).Unix(), CTime: now.AddDate(-1, 0, 0).Unix()},
		{Name: "Temp", Path: `Temp`, IsDir: true, OldSize: 0, NewSize: 1500 << 20, Delta: 1500 << 20, Kind: "added", HasChildren: true, MTime: now.Unix(), CTime: now.Unix()},
		{Name: "OldBuilds", Path: `OldBuilds`, IsDir: true, OldSize: 3 << 30, NewSize: 0, Delta: -(3 << 30), Kind: "removed", MTime: now.AddDate(0, -3, 0).Unix(), CTime: now.AddDate(-2, 0, 0).Unix()},
	}
	for i := 0; i < 24; i++ {
		name := fmt.Sprintf("cache-%02d", i)
		delta := int64(i%7-2) * (200 << 20)
		rows = append(rows, diff.Row{
			Name: name, Path: name, IsDir: true, HasChildren: true,
			OldSize: 1 << 30, NewSize: (1 << 30) + delta, Delta: delta,
			Kind: kindOf(delta), MTime: now.Add(-time.Duration(i) * time.Hour).Unix(),
			CTime: now.AddDate(0, -i, 0).Unix(),
		})
	}
	a.cmpCache[""] = rows
	for _, r := range rows {
		a.cmpNodes[r.Path] = r
	}
	a.snapSelected = 0
	tt := ui.NewTester(a.view, 1320, 860)
	if !tt.HasText("Windows") || !tt.HasText("+16.0 GB") {
		t.Fatalf("texts %q", tt.Texts())
	}
	if tt.HasText("创建时间") {
		t.Fatal("compare tree should not show creation time")
	}
	// A right click away from the name's text, within the row, opens its menu.
	box, ok := tt.Find("Windows")
	if !ok {
		t.Fatal("Windows not found")
	}
	tt.RightClickAt(box.X+box.W+80, box.Y+box.H/2)
	labels := tt.Menu()
	if len(labels) == 0 || labels[0] != "在资源管理器中显示" {
		t.Fatalf("menu = %q", labels)
	}
	if f, err := os.Create(filepath.Join("build", "ui-menu.png")); err == nil {
		png.Encode(f, tt.Image())
		f.Close()
	}
	tt.Key(0, ui.KeyEscape)
	// Filtering hides unrelated folders too, not only files.
	if err := tt.Click("变大"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if tt.HasText("OldBuilds") {
		t.Fatalf("变大 kept a removed folder: %q", tt.Texts())
	}
	if !tt.HasText("hiberfil.sys") || !tt.HasText("Temp") {
		t.Fatalf("变大 hid grown or added rows: %q", tt.Texts())
	}
	if err := tt.Click("全部"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	// Expanding a directory shows its children inline, indented under it.
	child := diff.Row{Name: "a.dll", Path: `Windows\a.dll`, OldSize: 40 << 30, NewSize: 44 << 30, Delta: 4 << 30, Kind: "grew"}
	a.cmpCache["Windows"] = []diff.Row{child}
	a.cmpNodes[child.Path] = child
	a.cmpTree.Open.Add("Windows")
	tt.Frame()
	if !tt.HasText("a.dll") {
		t.Fatalf("expanded texts %q", tt.Texts())
	}
	renderTo(t, a, "ui-compare.png")
}

func TestRenderBrowse(t *testing.T) {
	a := newApp(NewService())
	a.info = Info{Elevated: true}
	a.volumes = []ntfs.Volume{{Letter: "C", Label: "System"}}
	a.drive = "C"
	a.driveChoice = "C: System"
	now := time.Now()
	a.snapshots = []store.Info{{Path: `x\a.wtc`, ScannedAt: now, FileCount: 1234567, DirCount: 98765, TotalSize: 412 << 30}}
	a.currentPath = `x\a.wtc`
	a.mode = 1
	a.browseReady = true
	a.browseMeta = snapshot.Meta{
		Root: `C:\`, ScannedAt: now, FileCount: 1234567, DirCount: 98765,
		TotalSize: 412 << 30, FreeSize: 120 << 30, DurationMS: 13800,
	}
	a.browseRoot = browse.Node{Name: `C:\`, IsDir: true, HasChildren: true, Size: 412 << 30, Actual: -1}
	a.brNodes[""] = a.browseRoot
	nodes := []browse.Node{
		{Name: "Windows", Path: `Windows`, IsDir: true, HasChildren: true, Size: 96 << 30, Actual: -1, MTime: now.Add(-2 * time.Hour).Unix(), CTime: now.AddDate(-1, 0, 0).Unix()},
		{Name: "Users", Path: `Users`, IsDir: true, HasChildren: true, Size: 88 << 30, Actual: -1, MTime: now.Add(-26 * time.Hour).Unix(), CTime: now.AddDate(-2, 0, 0).Unix()},
		{Name: "Program Files", Path: `Program Files`, IsDir: true, HasChildren: true, Size: 60 << 30, Actual: -1, MTime: now.Add(-72 * time.Hour).Unix(), CTime: now.AddDate(-1, 0, 0).Unix()},
		{Name: "pagefile.sys", Path: `pagefile.sys`, Size: 8 << 30, Actual: -1, MTime: now.Add(-3 * time.Hour).Unix(), CTime: now.AddDate(-1, 0, 0).Unix()},
		{Name: "hiberfil.sys", Path: `hiberfil.sys`, Size: 6 << 30, Actual: -1, MTime: now.Add(-5 * time.Hour).Unix(), CTime: now.AddDate(-1, 0, 0).Unix()},
	}
	a.brCache[""] = nodes
	for _, n := range nodes {
		a.brNodes[n.Path] = n
	}
	a.snapSelected = 0
	tt := ui.NewTester(a.view, 1320, 860)
	if !tt.HasText("Windows") || !tt.HasText("23%") {
		t.Fatalf("texts %q", tt.Texts())
	}
	if !tt.HasText("创建时间") {
		t.Fatal("browse tree should show creation time")
	}
	child := browse.Node{Name: "System32", Path: `Windows\System32`, IsDir: true, HasChildren: true, Size: 40 << 30, Actual: -1}
	a.brCache["Windows"] = []browse.Node{child}
	a.brNodes[child.Path] = child
	a.brTree.Open.Add("Windows")
	tt.Frame()
	if !tt.HasText("System32") {
		t.Fatalf("expanded texts %q", tt.Texts())
	}
	renderTo(t, a, "ui-browse.png")
}
