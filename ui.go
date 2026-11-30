package main

import (
	"context"
	_ "embed"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"wintreecompare/internal/browse"
	"wintreecompare/internal/diff"
	"wintreecompare/internal/ntfs"
	"wintreecompare/internal/snapshot"
	"wintreecompare/internal/store"
)

//go:embed resources/wx.jpg
var wxQRJPG []byte

//go:embed resources/zfb.jpg
var zfbQRJPG []byte

var wxQRImage, zfbQRImage ui.ImageSource

func init() {
	wxQRImage, _ = ui.DecodeImage(wxQRJPG)
	zfbQRImage, _ = ui.DecodeImage(zfbQRJPG)
}

var thresholdValues = []int64{0, 1 << 20, 10 << 20, 100 << 20, 1 << 30}
var thresholdLabels = []string{"不限", "≥ 1 MB", "≥ 10 MB", "≥ 100 MB", "≥ 1 GB"}

var filterLabels = []string{"全部", "变大", "变小"}

// specifyDirLabel is the last option of the drive picker: choosing it asks
// for any directory to scan instead of a whole volume.
const specifyDirLabel = "指定任意目录…"

var cmpSortLabels = []string{
	"变化量 大→小", "变化量 小→大",
	"名称 A→Z", "名称 Z→A",
	"修改时间 新→旧", "修改时间 旧→新",
	"新大小 大→小", "新大小 小→大",
}

var brSortLabels = []string{
	"大小 大→小", "大小 小→大",
	"名称 A→Z", "名称 Z→A",
	"修改时间 新→旧", "修改时间 旧→新",
	"创建时间 新→旧", "创建时间 旧→新",
}

// emptyPaths marks a directory that has children without loading them yet:
// the outline draws its arrow, and the children load when it opens.
var emptyPaths = []string{}

var folderIcon = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16"><path fill="currentColor" d="M1.5 3.2h4l1.2 1.2h7.8c.6 0 1 .4 1 1v7.2c0 .6-.4 1-1 1h-13c-.6 0-1-.4-1-1V4.2c0-.6.4-1 1-1z"/></svg>`))
var fileIcon = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16"><path fill="none" stroke="currentColor" stroke-width="1.2" d="M4 1.5h5.5L13 5v9.5H4z"/><path fill="none" stroke="currentColor" stroke-width="1.2" d="M9.5 1.5V5H13"/></svg>`))
var chevronUpIcon = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16"><path fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round" d="M4 10l4-4 4 4"/></svg>`))
var chevronDownIcon = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16"><path fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round" d="M4 6l4 4 4-4"/></svg>`))
var gearIcon = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24"><path fill="currentColor" d="M19.14 12.94c.04-.3.06-.61.06-.94 0-.32-.02-.64-.07-.94l2.03-1.58a.49.49 0 0 0 .12-.61l-1.92-3.32a.488.488 0 0 0-.59-.22l-2.39.96c-.5-.38-1.03-.7-1.62-.94l-.36-2.54a.484.484 0 0 0-.48-.41h-3.84c-.24 0-.43.17-.47.41l-.36 2.54c-.59.24-1.13.57-1.62.94l-2.39-.96c-.22-.08-.47 0-.59.22L2.74 8.87c-.12.21-.08.47.12.61l2.03 1.58c-.05.3-.09.63-.09.94s.02.64.07.94l-2.03 1.58a.49.49 0 0 0-.12.61l1.92 3.32c.12.22.37.29.59.22l2.39-.96c.5.38 1.03.7 1.62.94l.36 2.54c.05.24.24.41.48.41h3.84c.24 0 .44-.17.47-.41l.36-2.54c.59-.24 1.13-.56 1.62-.94l2.39.96c.22.08.47 0 .59-.22l1.92-3.32c.12-.22.07-.47-.12-.61l-2.01-1.58zM12 15.6c-1.98 0-3.6-1.62-3.6-3.6s1.62-3.6 3.6-3.6 3.6 1.62 3.6 3.6-1.62 3.6-3.6 3.6z"/></svg>`))

var folderTint = ui.RGB(0xE8, 0xB3, 0x4B)
var fileTint = ui.RGB(0x8A, 0x94, 0xA6)

// App holds the window's state and builds its view.
type App struct {
	svc *Service
	win *mygo.Window

	info    Info
	volumes []ntfs.Volume
	drive   string

	driveChoice string
	basePath    string
	currentPath string
	snapshots   []store.Info

	mode    int // 0 compare, 1 browse one snapshot
	summary *diff.Summary

	loading  bool
	scanning bool
	progress ScanProgress
	cancel   context.CancelFunc
	errText  string

	filter    int
	threshold int
	sortCmp   int
	sortBr    int

	rowSelected  int
	snapSelected int
	snapChoice   ui.Selection[string]
	cmpChoice    ui.Selection[string]
	brChoice     ui.Selection[string]
	deleteArmed  bool
	noticeText   string
	rewardOpen   bool
	settingsOpen bool
	lang         int // 0 zh, 1 en
	theme        int // 0 system, 1 light, 2 dark
	// Whether deleting or trashing Windows' own system files is forbidden.
	blockSystemDelete bool

	// Whether each page's summary cards are shown. Collapsing them gives the
	// tree below more room.
	cmpCardsOpen bool
	brCardsOpen  bool

	// The tree's top in the previous frame, so its height can fill the
	// remaining space exactly (window height minus this and the padding).
	cmpTreeTop float32
	brTreeTop  float32

	// Comparison tree, loaded one directory at a time.
	cmpTree    ui.OutlineState[string]
	cmpStamp   uint64
	cmpCache   map[string][]diff.Row
	cmpNodes   map[string]diff.Row
	cmpLoading map[string]bool
	cmpFailed  map[string]bool
	cmpMax     map[string]int64
	cmpGen     int
	removed    map[string]bool

	// One snapshot browsed as a tree.
	brTree      ui.OutlineState[string]
	brStamp     uint64
	brCache     map[string][]browse.Node
	brNodes     map[string]browse.Node
	brLoading   map[string]bool
	brFailed    map[string]bool
	browseRoot  browse.Node
	browseMeta  snapshot.Meta
	browsePath  string
	browseReady bool
	browseSeq   int

	sidebarWidth float32
	snapList     ui.ListState
}

func newApp(svc *Service) *App {
	a := &App{
		svc:               svc,
		rowSelected:       -1,
		snapSelected:      -1,
		mode:              1,
		sidebarWidth:      300,
		cmpStamp:          1,
		brStamp:           1,
		cmpCache:          map[string][]diff.Row{},
		cmpNodes:          map[string]diff.Row{},
		cmpLoading:        map[string]bool{},
		cmpFailed:         map[string]bool{},
		cmpMax:            map[string]int64{},
		removed:           map[string]bool{},
		brCache:           map[string][]browse.Node{},
		brNodes:           map[string]browse.Node{},
		brLoading:         map[string]bool{},
		brFailed:          map[string]bool{},
		cmpCardsOpen:      false,
		brCardsOpen:       false,
		cmpTreeTop:        210,
		brTreeTop:         210,
		blockSystemDelete: true,
	}
	a.cmpTree.Open.Add("")
	a.brTree.Open.Add("")
	return a
}

// start loads the first data and gives the app its window.
func (a *App) start(win *mygo.Window) {
	a.win = win
	a.info = a.svc.Info()
	a.volumes = a.svc.Volumes()
	if len(a.volumes) > 0 {
		a.drive = a.volumes[0].Letter
		a.driveChoice = a.driveOption(a.volumes[0])
	}
	a.loadSnapshots()
}

func (a *App) update(fn func()) {
	w := a.win
	if w == nil || w.IsDestroyed() {
		return
	}
	w.Update(fn)
}

func (a *App) view(c *ui.Context) {
	c.SetMenuPresentation(ui.PopoverMenus)
	t := c.Theme()
	ui.Column(c).Fill().Children(func() {
		a.toolbar(c, t)
		ui.Divider(c)
		ui.Split(c, &a.sidebarWidth, func() {
			a.sidebar(c, t)
		}, func() {
			a.body(c, t)
		}).Fill()
	})
	a.rewardDialog(c, t)
	a.settingsDialog(c, t)
}

func (a *App) toolbar(c *ui.Context, t *ui.Theme) {
	ui.Row(c).Padding(14, 10).Gap(10).AlignItems(ui.Center).Children(func() {
		if a.mode == 1 {
			if len(a.snapshots) > 0 {
				a.browseBar(c, t)
			}
		} else if len(a.snapshots) >= 2 {
			a.compareBar(c, t)
		}
		ui.Spacer(c)

		if len(a.volumes) > 0 {
			before := a.driveChoice
			ui.Select(c, &a.driveChoice, a.driveOptions()).Width(200).Disabled(a.scanning)
			if a.driveChoice != before {
				switch a.driveChoice {
				case a.t(specifyDirLabel):
					a.driveChoice = before
					go a.pickDir()
				default:
					a.drive = driveOf(a.driveChoice)
					a.loadSnapshots()
				}
			}
		} else {
			ui.Text(c, a.t("没有可用的 NTFS 卷")).FontSize(12).TextColor(t.Danger)
		}

		ui.PrimaryButton(c, a.t("扫描")).Disabled(a.scanning || !a.info.Elevated || a.drive == "").OnClick(a.scan)
		if a.info.Elevated {
			ui.Text(c, a.t("管理员")).FontSize(12).TextColor(t.Success)
		} else {
			ui.Text(c, a.t("需要管理员")).FontSize(12).TextColor(t.Warning)
		}

		ui.Box(c).Width(1).Height(20).Background(t.Border)

		beforeView := a.mode
		// Browse is the first segment and the default; keep the internal mode
		// values (0 compare, 1 browse) and map the shown order to them.
		viewSel := 1 - a.mode
		ui.Segmented(c, &viewSel, a.t("浏览"), a.t("对比"))
		if sel := 1 - viewSel; sel != beforeView {
			a.mode = sel
			a.rowSelected = -1
			if a.mode == 1 {
				a.startBrowse()
			} else {
				a.browseSeq++
				a.svc.CloseBrowse()
				a.browseReady = false
				a.loading = false
			}
		}

		ui.Row(c).Shrink(0).Padding(5).Radius(6).OnClick(func() { a.settingsOpen = true }).Children(func() {
			ui.Icon(c, gearIcon).Size(18, 18).TextColor(t.TextMuted).Tooltip(a.t("设置"))
		})
	})
}

func (a *App) body(c *ui.Context, t *ui.Theme) {
	ui.Column(c).Fill().Padding(16).Gap(12).Children(func() {
		if a.scanning {
			a.progressPanel(c, t)
		}
		if a.errText != "" {
			a.errorPanel(c, t)
		}
		if a.noticeText != "" {
			a.noticePanel(c, t)
		}
		if a.mode == 1 {
			a.browseBody(c, t)
			return
		}
		a.compareBody(c, t)
	})
}

func (a *App) compareBody(c *ui.Context, t *ui.Theme) {
	if len(a.snapshots) < 2 {
		a.emptyState(c, t)
		return
	}
	if !a.summaryFresh() {
		a.emptyState(c, t)
		return
	}
	a.summaryCards(c, t)
	a.treeToolbar(c, t)
	a.compareTree(c, t)
}

func (a *App) browseBody(c *ui.Context, t *ui.Theme) {
	if len(a.snapshots) == 0 {
		a.emptyState(c, t)
		return
	}
	if !a.browseReady {
		if a.loading {
			ui.Column(c).Fill().Center().Gap(8).Children(func() {
				ui.Spinner(c)
				ui.Text(c, a.t("正在打开快照…")).FontSize(12).TextColor(t.TextMuted)
			})
		} else {
			a.emptyState(c, t)
		}
		return
	}
	a.browseSummary(c, t)
	a.browseTreeToolbar(c, t)
	a.browseTree(c, t)
}

func (a *App) progressPanel(c *ui.Context, t *ui.Theme) {
	ui.Column(c).Padding(12).Gap(8).Radius(8).Background(t.Surface).Border(1, t.Border).Children(func() {
		ui.Row(c).Gap(10).AlignItems(ui.Center).Children(func() {
			ui.Spinner(c)
			ui.Text(c, a.progress.Message).FontSize(13)
			ui.Spacer(c)
			ui.Textf(c, "%d%%", a.progress.Percent).FontSize(13).TextColor(t.TextMuted)
			if a.cancel != nil && ui.Button(c, a.t("取消")).Clicked() {
				a.cancel()
			}
		})
		ui.Progress(c, float64(a.progress.Percent)/100)
	})
}

func (a *App) errorPanel(c *ui.Context, t *ui.Theme) {
	ui.Row(c).Padding(10).Gap(10).AlignItems(ui.Center).Radius(8).
		Background(t.Surface).Border(1, t.Danger).Children(func() {
		ui.Text(c, a.errText).FontSize(13).TextColor(t.Danger).SingleLine().Grow(1)
		if ui.Button(c, a.t("关闭")).Clicked() {
			a.errText = ""
		}
	})
}

func (a *App) noticePanel(c *ui.Context, t *ui.Theme) {
	ui.Row(c).Padding(10).Gap(10).AlignItems(ui.Center).Radius(8).
		Background(t.Surface).Border(1, t.Success).Children(func() {
		ui.Text(c, a.noticeText).FontSize(12).SingleLine().Grow(1)
		if a.info.Elevated && ui.Button(c, a.t("重新扫描")).Clicked() {
			a.scan()
		}
		if ui.Button(c, a.t("关闭")).Clicked() {
			a.noticeText = ""
		}
	})
}

func (a *App) compareBar(c *ui.Context, t *ui.Theme) {
	labels, paths := a.snapshotOptions()

	ui.Text(c, a.t("基准")).FontSize(12).TextColor(t.TextMuted)
	baseLabel := labelOf(labels, paths, a.basePath)
	ui.Select(c, &baseLabel, labels).Width(190)
	if p := pathOf(paths, labels, baseLabel); p != "" {
		a.basePath = p
	}

	ui.Text(c, a.t("当前")).FontSize(12).TextColor(t.TextMuted)
	curLabel := labelOf(labels, paths, a.currentPath)
	ui.Select(c, &curLabel, labels).Width(190)
	if p := pathOf(paths, labels, curLabel); p != "" {
		a.currentPath = p
		a.snapSelected = indexOfPath(a.snapshots, p)
	}

	ui.PrimaryButton(c, a.t("对比")).Disabled(a.loading || !a.canCompare()).OnClick(a.compare)
	if a.loading {
		ui.Spinner(c)
		ui.Text(c, a.t("读取中…")).FontSize(12).TextColor(t.TextMuted)
	}
}

func (a *App) browseBar(c *ui.Context, t *ui.Theme) {
	labels, paths := a.snapshotOptions()
	ui.Text(c, a.t("快照")).FontSize(12).TextColor(t.TextMuted)
	curLabel := labelOf(labels, paths, a.currentPath)
	ui.Select(c, &curLabel, labels).Width(190)
	if p := pathOf(paths, labels, curLabel); p != "" && p != a.currentPath {
		a.currentPath = p
		a.snapSelected = indexOfPath(a.snapshots, p)
		a.startBrowse()
	}
	if ui.Button(c, a.t("重新打开")).Clicked() {
		a.browsePath = ""
		a.startBrowse()
	}
}

func (a *App) browseTreeToolbar(c *ui.Context, t *ui.Theme) {
	beforeSort := a.sortBr
	ui.Row(c).Gap(10).AlignItems(ui.Center).Children(func() {
		if ui.Button(c, a.t("全部收起")).Clicked() {
			a.brTree.Open.Clear()
			a.brTree.Open.Add("")
			a.rowSelected = -1
		}
		ui.Spacer(c)

		if a.sortBr < 0 || a.sortBr >= len(brSortLabels) {
			a.sortBr = 0
		}
		sLabels := a.loc(brSortLabels)
		ui.Text(c, a.t("排序")).FontSize(12).TextColor(t.TextMuted)
		sortLabel := sLabels[a.sortBr]
		ui.Select(c, &sortLabel, sLabels).Width(158)
		a.sortBr = labelIndex(sLabels, sortLabel, a.sortBr)
	})
	if a.sortBr != beforeSort {
		a.brStamp++
	}
}

func (a *App) summaryCards(c *ui.Context, t *ui.Theme) {
	sum := *a.summary
	if !a.cmpCardsOpen {
		compact := fmtCount(sum.New.FileCount) + a.t(" 文件 · 当前 ") + fmtBytes(sum.TotalNew) + a.t(" · 变化 ") + fmtSigned(sum.TotalDelta) + a.t(" · 可用空间 ") + fmtSigned(sum.FreeDelta)
		ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
			ui.Text(c, compact).FontSize(12).TextColor(t.TextMuted).SingleLine().Grow(1)
			a.cardsToggle(c, t, &a.cmpCardsOpen)
		})
		return
	}
	ui.Row(c).Gap(12).AlignItems(ui.Center).Children(func() {
		card(c, t, a.t("当前总量"), fmtBytes(sum.TotalNew), a.t("基准 ")+fmtBytes(sum.TotalOld), t.Text)
		card(c, t, a.t("大小变化"), fmtSigned(sum.TotalDelta), a.t("新 − 旧"), deltaColor(t, sum.TotalDelta))
		card(c, t, a.t("可用空间变化"), fmtSigned(sum.FreeDelta), a.t("扫描时的盘符余量"), freeColor(t, sum.FreeDelta))
		card(c, t, a.t("范围"), fmtCount(sum.New.FileCount)+a.t(" 文件"), fmtCount(sum.New.DirCount)+a.t(" 目录 · ")+fmtMillis(sum.New.DurationMS), t.Text)
		if !sum.UseActual {
			ui.Column(c).Width(200).Padding(12).Gap(4).Radius(8).Background(t.Surface).Border(1, t.Border).Children(func() {
				ui.Text(c, a.t("实际占用不可用")).FontSize(12).TextColor(t.Warning)
				ui.Text(c, a.t("两份快照未都采集到分配大小，已回退为逻辑大小")).FontSize(11).TextColor(t.TextMuted)
			})
		}
		ui.Spacer(c)
		a.cardsToggle(c, t, &a.cmpCardsOpen)
	})
}

// cardsToggle draws the small chevron that collapses or expands the summary
// cards, so the tree below can take the space.
func (a *App) cardsToggle(c *ui.Context, t *ui.Theme, open *bool) {
	icon := chevronDownIcon
	tip := a.t("展开汇总")
	if *open {
		icon = chevronUpIcon
		tip = a.t("收起汇总")
	}
	ui.Icon(c, icon).FontSize(14).TextColor(t.TextMuted).Tooltip(tip).OnClick(func() { *open = !*open })
}

func (a *App) browseSummary(c *ui.Context, t *ui.Theme) {
	root := a.browseRoot
	meta := a.browseMeta
	if !a.brCardsOpen {
		compact := a.t("总量 ") + fmtBytes(sizeOfNode(root)) + " · " + fmtCount(meta.FileCount) + a.t(" 文件 · ") + fmtCount(meta.DirCount) + a.t(" 目录 · 扫描 ") + meta.ScannedAt.Local().Format("2006-01-02 15:04")
		ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
			ui.Text(c, compact).FontSize(12).TextColor(t.TextMuted).SingleLine().Grow(1)
			a.cardsToggle(c, t, &a.brCardsOpen)
		})
		return
	}
	ui.Row(c).Gap(12).AlignItems(ui.Center).Children(func() {
		card(c, t, a.t("总量"), fmtBytes(sizeOfNode(root)), root.Name, t.Text)
		card(c, t, a.t("剩余空间"), fmtBytes(meta.FreeSize), a.t("扫描时的盘符余量"), t.Text)
		card(c, t, a.t("文件"), fmtCount(meta.FileCount), a.t("目录 ")+fmtCount(meta.DirCount), t.Text)
		card(c, t, a.t("扫描时间"), meta.ScannedAt.Local().Format("01-02 15:04"), meta.ScannedAt.Local().Format("2006-01-02")+" · "+fmtMillis(meta.DurationMS), t.Text)
		ui.Spacer(c)
		a.cardsToggle(c, t, &a.brCardsOpen)
	})
}

func card(c *ui.Context, t *ui.Theme, title, value, sub string, color ui.Color) {
	ui.Column(c).Width(190).Padding(12).Gap(3).Radius(8).Background(t.Surface).Border(1, t.Border).Children(func() {
		ui.Text(c, title).FontSize(12).TextColor(t.TextMuted)
		ui.Text(c, value).FontSize(20).Bold().TextColor(color).SingleLine()
		ui.Text(c, sub).FontSize(11).TextColor(t.TextMuted).SingleLine()
	})
}

func (a *App) treeToolbar(c *ui.Context, t *ui.Theme) {
	beforeSort, beforeFilter, beforeThr := a.sortCmp, a.filter, a.threshold
	ui.Row(c).Gap(10).AlignItems(ui.Center).Children(func() {
		if ui.Button(c, a.t("全部收起")).Clicked() {
			a.cmpTree.Open.Clear()
			a.cmpTree.Open.Add("")
			a.rowSelected = -1
		}
		ui.Spacer(c)

		if a.filter < 0 || a.filter >= len(filterLabels) {
			a.filter = 0
		}
		ui.Segmented(c, &a.filter, a.loc(filterLabels)...)

		ui.Text(c, a.t("最小变化")).FontSize(12).TextColor(t.TextMuted)
		if a.threshold < 0 || a.threshold >= len(thresholdLabels) {
			a.threshold = 0
		}
		tLabels := a.loc(thresholdLabels)
		threshold := tLabels[a.threshold]
		ui.Select(c, &threshold, tLabels).Width(116)
		for i, label := range tLabels {
			if label == threshold {
				a.threshold = i
				break
			}
		}

		if a.sortCmp < 0 || a.sortCmp >= len(cmpSortLabels) {
			a.sortCmp = 0
		}
		sLabels := a.loc(cmpSortLabels)
		ui.Text(c, a.t("排序")).FontSize(12).TextColor(t.TextMuted)
		sortLabel := sLabels[a.sortCmp]
		ui.Select(c, &sortLabel, sLabels).Width(158)
		a.sortCmp = labelIndex(sLabels, sortLabel, a.sortCmp)
	})
	if a.sortCmp != beforeSort || a.filter != beforeFilter || a.threshold != beforeThr {
		a.cmpStamp++
	}
	// The 变小 filter needs the "any shrinking item below" index, which is
	// built lazily. Reopen the comparison when entering that filter so the
	// index is available without paying for it in the default view.
	if a.filter == 2 && beforeFilter != 2 && a.mode == 0 && a.canCompare() && !a.loading {
		a.compare()
	}
}

func (a *App) compareTree(c *ui.Context, t *ui.Theme) {
	a.cmpTree.List.Selected = &a.rowSelected
	a.cmpTree.List.Selection = &a.cmpChoice
	a.cmpTree.List.RowHeight = 26
	cols := []ui.TableColumn{
		{Title: a.t("名称")},
		{Title: a.t("修改时间"), Width: 170},
		{Title: a.t("旧"), Width: 92, Align: ui.End},
		{Title: a.t("新"), Width: 92, Align: ui.End},
		{Title: a.t("变化"), Width: 168, Align: ui.End},
	}
	a.cmpTree.Generation = a.cmpStamp
	tbl := ui.OutlineTable(c, &a.cmpTree, cols, []string{""}, a.cmpChildren, func(path string, col int) {
		row := a.cmpRow(path)
		switch col {
		case 0:
			nameEl := ui.Row(c).Fill().Gap(5).AlignItems(ui.Center)
			a.withMenu(nameEl, path)
			nameEl.Children(func() {
				a.rowIcon(c, row.IsDir)
				a.nameText(c, row.Name, t)
			})
		case 1:
			cell := a.cellBox(c, path)
			cell.Children(func() {
				ui.Text(c, fmtTime(row.MTime)).FontSize(11).SingleLine()
				if row.Kind == "removed" {
					a.removedBadge(c, t)
				}
			})
		case 2:
			cell := a.cellBox(c, path)
			cell.Children(func() {
				ui.Text(c, fmtBytes(row.OldSize)).TextAlign(ui.End).Grow(1)
			})
		case 3:
			cell := a.cellBox(c, path)
			cell.Children(func() {
				ui.Text(c, fmtBytes(row.NewSize)).TextAlign(ui.End).Grow(1)
			})
		case 4:
			a.withMenu(a.deltaCell(c, t, path, row), path)
		}
	})
	tbl.Height(a.fitTreeHeight(c, tbl, &a.cmpTreeTop)).Clip()
	if tbl.Submitted() {
		if path, ok := a.cmpSelected(); ok {
			a.activateCompare(path)
		}
	}
}

func (a *App) browseTree(c *ui.Context, t *ui.Theme) {
	a.brTree.List.Selected = &a.rowSelected
	a.brTree.List.Selection = &a.brChoice
	a.brTree.List.RowHeight = 26
	cols := []ui.TableColumn{
		{Title: a.t("名称")},
		{Title: a.t("修改时间"), Width: 130},
		{Title: a.t("创建时间"), Width: 130},
		{Title: a.t("大小"), Width: 108, Align: ui.End},
		{Title: a.t("占比"), Width: 72, Align: ui.End},
		{Title: a.t("类型"), Width: 56},
	}
	a.brTree.Generation = a.brStamp
	tbl := ui.OutlineTable(c, &a.brTree, cols, []string{""}, a.brChildren, func(path string, col int) {
		node := a.brNode(path)
		switch col {
		case 0:
			name := node.Name
			if path != "" {
				name = leafName(name)
			}
			nameEl := ui.Row(c).Fill().Gap(5).AlignItems(ui.Center)
			a.withMenu(nameEl, path)
			nameEl.Children(func() {
				a.rowIcon(c, node.IsDir)
				a.nameText(c, name, t).Grow(1)
			})
		case 1:
			cell := a.cellBox(c, path)
			cell.Children(func() {
				ui.Text(c, fmtTime(node.MTime)).FontSize(11).SingleLine()
			})
		case 2:
			cell := a.cellBox(c, path)
			cell.Children(func() {
				ui.Text(c, fmtTime(node.CTime)).FontSize(11).SingleLine()
			})
		case 3:
			cell := a.cellBox(c, path)
			cell.Children(func() {
				ui.Text(c, fmtBytes(sizeOfNode(node))).TextAlign(ui.End).Grow(1)
			})
		case 4:
			cell := a.cellBox(c, path)
			cell.Children(func() {
				ui.Text(c, percentOf(sizeOfNode(node), sizeOfNode(a.browseRoot))).TextAlign(ui.End).Grow(1)
			})
		case 5:
			kind := a.t("文件")
			if node.IsDir {
				kind = a.t("目录")
			}
			if node.Tag != 0 {
				kind = a.t("链接")
			}
			cell := a.cellBox(c, path)
			cell.Children(func() {
				ui.Text(c, kind).FontSize(12)
			})
		}
	})
	tbl.Height(a.fitTreeHeight(c, tbl, &a.brTreeTop)).Clip()
	if tbl.Submitted() {
		if path, ok := a.brSelected(); ok {
			node := a.brNode(path)
			if node.IsDir {
				if a.brTree.Open.Has(path) {
					a.brTree.Open.Remove(path)
				} else {
					a.brTree.Open.Add(path)
				}
			} else {
				a.reveal(path)
			}
		}
	}
}

func (a *App) cmpSelected() (string, bool) {
	if a.rowSelected < 0 || a.rowSelected >= a.cmpTree.Rows() {
		return "", false
	}
	return a.cmpTree.Item(a.rowSelected), true
}

func (a *App) brSelected() (string, bool) {
	if a.rowSelected < 0 || a.rowSelected >= a.brTree.Rows() {
		return "", false
	}
	return a.brTree.Item(a.rowSelected), true
}

// nameText draws a row's name, marking Windows built-in system files and
// folders in green so they stand out from user data.
func (a *App) nameText(c *ui.Context, name string, t *ui.Theme) ui.Element {
	el := ui.Text(c, name).SingleLine()
	if isWindowsSystem(name) {
		el.TextColor(t.Success).Tooltip(a.t("Windows 内置系统文件，请勿删除"))
	}
	return el
}

func (a *App) rowIcon(c *ui.Context, isDir bool) {
	icon := fileIcon
	color := fileTint
	if isDir {
		icon = folderIcon
		color = folderTint
	}
	ui.Icon(c, icon).FontSize(14).TextColor(color)
}

// removedBadge marks a row whose file exists in the old snapshot but not in
// the new one.
func (a *App) removedBadge(c *ui.Context, t *ui.Theme) {
	ui.Row(c).Padding(1, 5).Radius(3).Background(t.Surface).Border(1, t.Border).Children(func() {
		ui.Text(c, a.t("已删除")).FontSize(9).TextColor(t.Danger)
	})
}

// cellBox fills a table cell so a right click anywhere in it opens the row's
// menu, not only on the text.
func (a *App) cellBox(c *ui.Context, path string) ui.Element {
	el := ui.Row(c).Fill().Gap(6).AlignItems(ui.Center)
	a.withMenu(el, path)
	return el
}

func (a *App) withMenu(el ui.Element, path string) ui.Element {
	if path == "" {
		return el
	}
	return el.ContextMenu(func(m *ui.Menu) {
		a.rowMenu(m, path)
	})
}

func (a *App) rowMenu(m *ui.Menu, path string) {
	if path == "" {
		return
	}
	if m.Item(a.t("在资源管理器中显示")).Chosen() {
		a.reveal(path)
	}
	m.Separator()
	targets := a.rowTargets(path)
	blocked := a.anyProtected(targets)
	if m.Item(a.t("移到回收站")).Disabled(blocked).Chosen() {
		go a.trashPaths(targets)
	}
	if m.Item(a.t("快速删除…")).Danger().Disabled(blocked).Chosen() {
		go a.confirmDeletePaths(targets)
	}
}

// rowTargets returns the paths a row action applies to: every chosen row when
// the row is part of a multi-selection, else just this row.
func (a *App) rowTargets(path string) []string {
	if path == "" {
		return nil
	}
	sel := &a.cmpChoice
	if a.mode == 1 {
		sel = &a.brChoice
	}
	if sel.Len() > 1 && sel.Has(path) {
		return a.selectedPaths(sel)
	}
	return []string{path}
}

// selectedPaths lists the chosen rows' paths, leaving out the root.
func (a *App) selectedPaths(sel *ui.Selection[string]) []string {
	out := make([]string, 0, sel.Len())
	for p := range sel.All() {
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}

func (a *App) trashPaths(paths []string) {
	if len(paths) == 0 {
		return
	}
	paths, blocked := a.filterProtected(paths)
	if len(paths) == 0 {
		if blocked > 0 {
			a.update(func() { a.errText = fmt.Sprintf(a.t("已跳过 %d 个受保护的系统文件"), blocked) })
		}
		return
	}
	var errs []string
	if blocked > 0 {
		errs = append(errs, fmt.Sprintf(a.t("已跳过 %d 个受保护的系统文件"), blocked))
	}
	done := make([]string, 0, len(paths))
	for _, p := range paths {
		if err := a.svc.Trash(context.Background(), p); err != nil {
			errs = append(errs, err.Error())
			continue
		}
		done = append(done, p)
	}
	a.update(func() {
		for _, p := range done {
			a.markRemoved(p)
			a.cmpChoice.Remove(p)
			a.brChoice.Remove(p)
		}
		if len(errs) > 0 {
			a.errText = strings.Join(errs, "；")
		}
	})
}

func (a *App) confirmDeletePaths(paths []string) {
	if len(paths) == 0 {
		return
	}
	paths, blocked := a.filterProtected(paths)
	if len(paths) == 0 {
		if blocked > 0 {
			a.update(func() { a.errText = fmt.Sprintf(a.t("已跳过 %d 个受保护的系统文件"), blocked) })
		}
		return
	}
	message := a.t("彻底删除？")
	detail := paths[0] + "\n\n" + a.t("目录会连同其中的所有内容一起删除，此操作无法恢复。")
	if len(paths) > 1 {
		message = fmt.Sprintf(a.t("彻底删除 %d 项？"), len(paths))
		detail = a.t("所选项目会连同其中的所有内容一起删除，此操作无法恢复。")
	}
	res, err := mygo.Dialog.Message(mygo.MessageOptions{
		Parent:             a.win,
		Type:               mygo.MessageWarning,
		Message:            message,
		Detail:             detail,
		Buttons:            []string{a.t("取消"), a.t("删除")},
		DestructiveButtons: []int{1},
		DefaultButton:      0,
		CancelButton:       0,
	})
	if err != nil || res.Button != 1 {
		return
	}
	var errs []string
	if blocked > 0 {
		errs = append(errs, fmt.Sprintf(a.t("已跳过 %d 个受保护的系统文件"), blocked))
	}
	done := make([]string, 0, len(paths))
	for _, p := range paths {
		if err := a.svc.DeletePath(context.Background(), p); err != nil {
			errs = append(errs, err.Error())
			continue
		}
		done = append(done, p)
	}
	a.update(func() {
		for _, p := range done {
			a.markRemoved(p)
			a.cmpChoice.Remove(p)
			a.brChoice.Remove(p)
		}
		if len(errs) > 0 {
			a.errText = strings.Join(errs, "；")
		}
	})
}

func (a *App) markRemoved(path string) {
	if a.removed == nil {
		a.removed = map[string]bool{}
	}
	a.removed[path] = true
	delete(a.cmpCache, path)
	delete(a.brCache, path)
	a.rowSelected = -1
	a.cmpStamp++
	a.brStamp++
}

func (a *App) isRemoved(path string) bool {
	if len(a.removed) == 0 {
		return false
	}
	for {
		if a.removed[path] {
			return true
		}
		if path == "" {
			return false
		}
		path = parentPath(path)
	}
}

func (a *App) deltaCell(c *ui.Context, t *ui.Theme, path string, row diff.Row) ui.Element {
	if path == "" {
		return ui.Text(c, fmtSigned(row.Delta)).TextAlign(ui.End).Bold().TextColor(deltaColor(t, row.Delta))
	}
	max := a.cmpMax[parentPath(path)]
	width := float32(0)
	if max > 0 && row.Delta != 0 {
		d := row.Delta
		if d < 0 {
			d = -d
		}
		width = 6 + 30*float32(d)/float32(max)
	}
	el := ui.Row(c).Fill().Gap(6).AlignItems(ui.Center)
	el.Children(func() {
		if width > 0 {
			ui.Box(c).Width(width).Height(4).Radius(2).Background(deltaColor(t, row.Delta))
		}
		ui.Text(c, fmtSigned(row.Delta)).TextAlign(ui.End).Bold().TextColor(deltaColor(t, row.Delta)).Grow(1)
	})
	return el
}

func (a *App) sortCompareRows(rows []diff.Row) {
	sort.SliceStable(rows, func(i, j int) bool {
		x, y := rows[i], rows[j]
		switch a.sortCmp {
		case 0:
			if d := absDelta(x) - absDelta(y); d != 0 {
				return d > 0
			}
		case 1:
			if d := absDelta(x) - absDelta(y); d != 0 {
				return d < 0
			}
		case 2, 3:
			if x.IsDir != y.IsDir {
				return x.IsDir
			}
			n := strings.Compare(strings.ToLower(x.Name), strings.ToLower(y.Name))
			if n != 0 {
				if a.sortCmp == 2 {
					return n < 0
				}
				return n > 0
			}
			return false
		case 4, 5:
			if x.MTime != y.MTime {
				return timeBefore(x.MTime, y.MTime, a.sortCmp == 4)
			}
		case 6:
			if x.NewSize != y.NewSize {
				return x.NewSize > y.NewSize
			}
		case 7:
			if x.NewSize != y.NewSize {
				return x.NewSize < y.NewSize
			}
		}
		return strings.ToLower(x.Name) < strings.ToLower(y.Name)
	})
}

func (a *App) sortBrowseNodes(nodes []browse.Node) {
	sort.SliceStable(nodes, func(i, j int) bool {
		x, y := nodes[i], nodes[j]
		switch a.sortBr {
		case 0:
			if sx, sy := sizeOfNode(x), sizeOfNode(y); sx != sy {
				return sx > sy
			}
		case 1:
			if sx, sy := sizeOfNode(x), sizeOfNode(y); sx != sy {
				return sx < sy
			}
		case 2, 3:
			if x.IsDir != y.IsDir {
				return x.IsDir
			}
			n := strings.Compare(strings.ToLower(x.Name), strings.ToLower(y.Name))
			if n != 0 {
				if a.sortBr == 2 {
					return n < 0
				}
				return n > 0
			}
			return false
		case 4, 5:
			if x.MTime != y.MTime {
				return timeBefore(x.MTime, y.MTime, a.sortBr == 4)
			}
		case 6, 7:
			if x.CTime != y.CTime {
				return timeBefore(x.CTime, y.CTime, a.sortBr == 6)
			}
		}
		return strings.ToLower(x.Name) < strings.ToLower(y.Name)
	})
}

func absDelta(r diff.Row) int64 {
	if r.Delta < 0 {
		return -r.Delta
	}
	return r.Delta
}

// timeBefore orders timestamps, keeping unknown (0) times last either way.
func timeBefore(x, y int64, newerFirst bool) bool {
	if x == 0 {
		return false
	}
	if y == 0 {
		return true
	}
	if newerFirst {
		return x > y
	}
	return x < y
}

func (a *App) cmpRow(path string) diff.Row {
	if path == "" && a.summary != nil {
		return diff.Row{
			Name:        a.drive + `:\`,
			Path:        "",
			IsDir:       true,
			OldSize:     a.summary.TotalOld,
			NewSize:     a.summary.TotalNew,
			Delta:       a.summary.TotalDelta,
			Kind:        kindOf(a.summary.TotalDelta),
			HasChildren: true,
		}
	}
	return a.cmpNodes[path]
}

func (a *App) cmpChildren(path string) []string {
	if path == "" {
		if !a.summaryFresh() {
			return nil
		}
	} else {
		node, ok := a.cmpNodes[path]
		if !ok || !node.IsDir {
			return nil
		}
		if !a.cmpTree.Open.Has(path) {
			if node.HasChildren {
				return emptyPaths
			}
			return nil
		}
	}

	rows, ok := a.cmpCache[path]
	if !ok {
		if a.cmpFailed[path] {
			return emptyPaths
		}
		if !a.cmpLoading[path] {
			a.cmpLoading[path] = true
			go a.loadCompare(path, a.cmpGen)
		}
		return emptyPaths
	}

	visible := make([]diff.Row, 0, len(rows))
	var max int64
	for _, r := range rows {
		if a.isRemoved(r.Path) || !a.showInTree(r) {
			continue
		}
		visible = append(visible, r)
		if d := absDelta(r); d > max {
			max = d
		}
	}
	a.cmpMax[path] = max
	a.sortCompareRows(visible)

	out := make([]string, 0, len(visible))
	for _, r := range visible {
		out = append(out, r.Path)
	}
	return out
}

func (a *App) brNode(path string) browse.Node {
	if path == "" {
		return a.browseRoot
	}
	return a.brNodes[path]
}

func (a *App) brChildren(path string) []string {
	if !a.browseReady {
		return nil
	}
	node := a.brNode(path)
	if path != "" && node.Path == "" {
		return nil
	}
	if !node.IsDir {
		return nil
	}
	if path != "" && !a.brTree.Open.Has(path) {
		if node.HasChildren {
			return emptyPaths
		}
		return nil
	}

	nodes, ok := a.brCache[path]
	if !ok {
		if a.brFailed[path] {
			return emptyPaths
		}
		if !a.brLoading[path] {
			a.brLoading[path] = true
			go a.loadBrowse(path, a.browseSeq)
		}
		return emptyPaths
	}
	visible := make([]browse.Node, 0, len(nodes))
	for _, n := range nodes {
		if a.isRemoved(n.Path) {
			continue
		}
		visible = append(visible, n)
	}
	a.sortBrowseNodes(visible)

	out := make([]string, 0, len(visible))
	for _, n := range visible {
		out = append(out, n.Path)
	}
	return out
}

func (a *App) loadCompare(rel string, gen int) {
	rows, err := a.svc.Children(context.Background(), rel)
	a.update(func() {
		delete(a.cmpLoading, rel)
		if gen != a.cmpGen {
			return
		}
		if err != nil {
			a.cmpFailed[rel] = true
			a.errText = err.Error()
			return
		}
		a.cmpCache[rel] = rows
		for _, r := range rows {
			a.cmpNodes[r.Path] = r
		}
		a.cmpStamp++
	})
}

func (a *App) loadBrowse(rel string, seq int) {
	nodes, err := a.svc.BrowseChildren(context.Background(), rel)
	a.update(func() {
		delete(a.brLoading, rel)
		if seq != a.browseSeq {
			return
		}
		if err != nil {
			a.brFailed[rel] = true
			a.errText = err.Error()
			return
		}
		a.brCache[rel] = nodes
		for _, n := range nodes {
			a.brNodes[n.Path] = n
		}
		a.brStamp++
	})
}

// showInTree filters rows by direction and minimum change. 变小 keeps a
// folder only when it shrank or a shrunk item lies below it, so the tree
// shows just the shrunk items and the folders on their way down.
func (a *App) showInTree(r diff.Row) bool {
	limit := thresholdValues[a.threshold]
	d := r.Delta
	if d < 0 {
		d = -d
	}
	if a.filter == 0 {
		return limit == 0 || d >= limit
	}
	if a.filter == 2 {
		if r.IsDir {
			if r.Delta < 0 {
				return d >= limit
			}
			return r.ShrinkBelow
		}
		return r.Delta < 0 && d >= limit
	}
	if r.Delta <= 0 {
		return false
	}
	return d >= limit
}

func (a *App) activateCompare(path string) {
	if path == "" {
		if a.cmpTree.Open.Has("") {
			a.cmpTree.Open.Remove("")
		} else {
			a.cmpTree.Open.Add("")
		}
		return
	}
	row := a.cmpNodes[path]
	if !row.IsDir {
		a.reveal(path)
		return
	}
	if a.cmpTree.Open.Has(path) {
		a.cmpTree.Open.Remove(path)
	} else {
		a.cmpTree.Open.Add(path)
	}
}

func (a *App) emptyState(c *ui.Context, t *ui.Theme) {
	ui.Column(c).Fill().Center().Gap(10).Children(func() {
		if len(a.snapshots) == 0 {
			ui.Text(c, a.t("还没有快照")).FontSize(18).Bold()
			ui.Text(c, a.t("选择一个 NTFS 盘符，点击「扫描」记录一份 $MFT 快照。再扫描一次后，两份快照会自动对比。")).
				FontSize(13).TextColor(t.TextMuted).MaxWidth(560).TextAlign(ui.Center)
		} else if a.mode == 1 {
			ui.Text(c, a.t("选择一份快照后点击「重新打开」")).FontSize(18).Bold()
			ui.Text(c, a.t("浏览模式把单个快照展开成目录树，按大小排序，可以直接展开看里面是谁占地方。")).
				FontSize(13).TextColor(t.TextMuted).MaxWidth(560).TextAlign(ui.Center)
		} else if len(a.snapshots) == 1 {
			ui.Text(c, a.t("再扫描一次就能对比")).FontSize(18).Bold()
			ui.Text(c, a.t("已经有一份快照。等空间发生变化后再扫描一次，两份快照会自动对比。")).
				FontSize(13).TextColor(t.TextMuted).MaxWidth(560).TextAlign(ui.Center)
		} else if a.canCompare() {
			ui.Text(c, a.t("点击「对比」开始分析")).FontSize(18).Bold()
			ui.Text(c, a.t("已选好基准与当前快照，点击「对比」查看这段时间里谁变大了。红色变大，绿色变小。")).
				FontSize(13).TextColor(t.TextMuted).MaxWidth(560).TextAlign(ui.Center)
		} else {
			ui.Text(c, a.t("选择两份不同的快照")).FontSize(18).Bold()
			ui.Text(c, a.t("基准是较早的一份，当前是较新的一份。两份不能是同一份。")).
				FontSize(13).TextColor(t.TextMuted).MaxWidth(560).TextAlign(ui.Center)
		}
		if !a.info.Elevated {
			ui.Text(c, a.t("读取 $MFT 需要管理员权限：请关闭程序，右键「以管理员身份运行」。")).
				FontSize(12).TextColor(t.Warning).MaxWidth(560).TextAlign(ui.Center)
		}
	})
}

func (a *App) sidebar(c *ui.Context, t *ui.Theme) {
	ui.Column(c).Fill().Padding(12).Gap(10).Children(func() {
		ui.Row(c).AlignItems(ui.Center).Children(func() {
			ui.Text(c, a.t("快照")).FontSize(14).Bold()
			ui.Spacer(c)
			if ui.Button(c, a.t("打开目录")).Clicked() {
				go func() {
					if err := a.svc.OpenDataDir(context.Background()); err != nil {
						a.update(func() { a.errText = err.Error() })
					}
				}()
			}
		})

		var sel *store.Info
		if a.snapSelected >= 0 && a.snapSelected < len(a.snapshots) {
			sel = &a.snapshots[a.snapSelected]
		}
		if sel != nil {
			targets := a.chosenSnapshotPaths()
			n := len(targets)
			ui.Textf(c, a.t("%s 文件 · %s 个目录"), fmtCount(sel.FileCount), fmtCount(sel.DirCount)).
				FontSize(11).TextColor(t.TextMuted)
			ui.Textf(c, a.t("%s 总量 · 扫描用时 %s"), fmtBytes(sizeOfSnapshot(*sel)), fmtMillis(sel.DurationMS)).
				FontSize(11).TextColor(t.TextMuted)
			ui.Text(c, a.t("扫描路径：")+sel.Root).FontSize(10).TextColor(t.TextMuted).SingleLine().Tooltip(sel.Root)
			if n > 1 {
				ui.Textf(c, a.t("已选 %d 份快照（Ctrl/Shift 多选）"), n).FontSize(11).TextColor(t.TextMuted)
			}

			ui.Row(c).Gap(8).Children(func() {
				if a.mode == 0 && n == 1 && ui.Button(c, a.t("设为基准")).Clicked() {
					a.basePath = sel.Path
					if a.currentPath == a.basePath {
						for _, s := range a.snapshots {
							if s.Path != a.basePath {
								a.currentPath = s.Path
								break
							}
						}
					}
				}
				if a.deleteArmed {
					if ui.Button(c, fmt.Sprintf(a.t("确认删除（%d）"), n)).Clicked() {
						a.deleteSelected()
					}
					if ui.Button(c, a.t("取消")).Clicked() {
						a.deleteArmed = false
					}
				} else {
					label := a.t("删除")
					if n > 1 {
						label = fmt.Sprintf(a.t("删除选中（%d）"), n)
					}
					if ui.Button(c, label).Clicked() {
						a.deleteArmed = true
					}
				}
			})
		} else if len(a.snapshots) > 0 {
			ui.Text(c, a.t("点击下方快照查看详情")).FontSize(11).TextColor(t.TextMuted)
		} else {
			ui.Text(c, a.t("当前盘符还没有快照。")).FontSize(12).TextColor(t.TextMuted)
		}

		ui.Divider(c)

		if len(a.snapshots) > 0 {
			if a.snapSelected >= len(a.snapshots) {
				a.snapSelected = -1
			}
			a.snapList.Selected = &a.snapSelected
			a.snapList.Selection = &a.snapChoice
			a.snapList.Key = func(i int) any { return a.snapshots[i].Path }
			a.snapList.Label = func(i int) string {
				return a.snapshots[i].ScannedAt.Format("2006-01-02 15:04:05")
			}
			cols := []ui.TableColumn{
				{Title: a.t("时间")},
				{Title: a.t("总量"), Width: 84, Align: ui.End},
			}
			tbl := ui.Table(c, &a.snapList, cols, len(a.snapshots), func(r, col int) {
				s := a.snapshots[r]
				switch col {
				case 0:
					ui.Row(c).Fill().AlignItems(ui.Center).ContextMenu(func(m *ui.Menu) { a.snapMenu(m, s.Path) }).Children(func() {
						ui.Column(c).Gap(1).Children(func() {
							ui.Text(c, s.ScannedAt.Format("2006-01-02 15:04:05")).FontSize(13).SingleLine()
							ui.Textf(c, a.t("%s 文件"), fmtCount(s.FileCount)).FontSize(10).SingleLine()
							rootColor := t.TextMuted
							if a.snapChoice.Has(s.Path) {
								rootColor = t.AccentText
							}
							ui.Text(c, s.Root).FontSize(10).TextColor(rootColor).SingleLine().Tooltip(s.Root)
						})
					})
				case 1:
					ui.Row(c).Fill().AlignItems(ui.Center).Justify(ui.End).ContextMenu(func(m *ui.Menu) { a.snapMenu(m, s.Path) }).Children(func() {
						ui.Text(c, fmtBytes(sizeOfSnapshot(s))).FontSize(12).TextAlign(ui.End)
					})
				}
			})
			tbl.Grow(1).Clip()
			if tbl.Changed() {
				a.deleteArmed = false
				if a.snapSelected >= 0 && a.snapSelected < len(a.snapshots) {
					a.currentPath = a.snapshots[a.snapSelected].Path
					if a.mode == 1 {
						a.startBrowse()
					}
				}
			}
		} else {
			ui.Text(c, a.t("扫描后快照会显示在这里。")).FontSize(11).TextColor(t.TextMuted)
			ui.Spacer(c)
		}

		a.supportFooter(c, t)
	})
}

const projectURL = "https://github.com/leesings/WinTreeCompare"

func (a *App) supportFooter(c *ui.Context, t *ui.Theme) {
	ui.Column(c).FillWidth().Padding(8).Gap(3).Radius(8).
		Background(t.Surface).Border(1, t.Border).Children(func() {
		ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
			ui.Text(c, a.t("请作者喝杯饮料")).FontSize(12).Bold()
			ui.Spacer(c)
			if ui.Button(c, a.t("去赞赏")).Clicked() {
				a.rewardOpen = true
			}
			if ui.Button(c, a.t("点 Star")).Clicked() {
				go func() {
					if err := mygo.Shell.OpenExternal(projectURL); err != nil {
						a.update(func() { a.errText = err.Error() })
					}
				}()
			}
		})
		ui.Text(c, a.t("项目免费开源。如果它帮到了你，可以请作者喝杯饮料。")).
			FontSize(10).TextColor(t.TextMuted)
		ui.Link(c, projectURL, projectURL).FontSize(10).Underline()
	})
}

func (a *App) rewardDialog(c *ui.Context, t *ui.Theme) {
	ui.Modal(c, &a.rewardOpen, func() {
		ui.Column(c).Width(560).Gap(16).Children(func() {
			ui.Text(c, a.t("请作者喝杯饮料")).FontSize(20).Bold()
			ui.Text(c, a.t("项目免费开源。如果它帮到了你，可以扫码赞赏支持作者。")).
				FontSize(13).TextColor(t.TextMuted)
			ui.Row(c).Gap(24).Justify(ui.Center).Children(func() {
				a.rewardQR(c, t, a.t("微信"), wxQRImage, wxQRJPG, "wx.jpg")
				a.rewardQR(c, t, a.t("支付宝"), zfbQRImage, zfbQRJPG, "zfb.jpg")
			})
			ui.Row(c).Gap(8).Justify(ui.End).Children(func() {
				if ui.PrimaryButton(c, a.t("关闭")).Clicked() {
					a.rewardOpen = false
				}
			})
		})
	})
}

func (a *App) settingsDialog(c *ui.Context, t *ui.Theme) {
	beforeLang, beforeTheme := a.lang, a.theme
	beforeBlock := a.blockSystemDelete
	ui.Modal(c, &a.settingsOpen, func() {
		ui.Column(c).Width(420).Gap(16).Children(func() {
			ui.Text(c, a.t("设置")).FontSize(20).Bold()

			ui.Text(c, a.t("语言")).FontSize(12).TextColor(t.TextMuted)
			ui.Segmented(c, &a.lang, "中文", "English").FillWidth()

			ui.Text(c, a.t("主题")).FontSize(12).TextColor(t.TextMuted)
			ui.Segmented(c, &a.theme, a.t("系统默认"), a.t("亮色"), a.t("暗色")).FillWidth()

			ui.Column(c).Gap(4).Children(func() {
				ui.Row(c).AlignItems(ui.Center).Gap(10).Children(func() {
					ui.Text(c, a.t("禁止删除系统文件")).Grow(1)
					ui.Switch(c, &a.blockSystemDelete)
				})
				ui.Text(c, a.t("系统文件会以绿色名称标出，开启后无法删除或移到回收站。")).FontSize(11).TextColor(t.TextMuted)
			})

			ui.Row(c).Gap(8).Justify(ui.End).Children(func() {
				if ui.PrimaryButton(c, a.t("关闭")).Clicked() {
					a.settingsOpen = false
				}
			})
		})
	})
	if a.lang != beforeLang || a.theme != beforeTheme || a.blockSystemDelete != beforeBlock {
		if a.theme != beforeTheme {
			a.applyTheme()
		}
		a.saveSettings()
	}
}

func (a *App) rewardQR(c *ui.Context, t *ui.Theme, label string, img ui.ImageSource, data []byte, name string) {
	ui.Column(c).Gap(6).AlignItems(ui.Center).Children(func() {
		if img != nil {
			ui.Image(c, img).Width(260).Height(260).Radius(10).Clip().
				Label(label + "赞赏码").Tooltip("点击查看" + label + "赞赏码原图").
				OnClick(func() { go a.openQR(data, name) })
		}
		ui.Text(c, label+"赞赏码").FontSize(13).TextColor(t.TextMuted)
	})
}

func (a *App) openQR(data []byte, name string) {
	dir := filepath.Join(os.TempDir(), "WinTreeCompare")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		a.update(func() { a.errText = err.Error() })
		return
	}
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, data, 0o644); err != nil {
		a.update(func() { a.errText = err.Error() })
		return
	}
	if err := mygo.Shell.OpenPath(p); err != nil {
		a.update(func() { a.errText = err.Error() })
	}
}

func (a *App) reveal(rel string) {
	if rel == "" {
		return
	}
	go func() {
		if err := a.svc.Reveal(context.Background(), rel); err != nil {
			a.update(func() { a.errText = err.Error() })
		}
	}()
}

func (a *App) compare() {
	if a.loading || !a.canCompare() {
		return
	}
	a.loading = true
	a.errText = ""
	a.cmpGen++
	gen := a.cmpGen
	a.cmpCache = map[string][]diff.Row{}
	a.cmpNodes = map[string]diff.Row{}
	a.cmpLoading = map[string]bool{}
	a.cmpFailed = map[string]bool{}
	a.cmpMax = map[string]int64{}
	a.cmpTree = ui.OutlineState[string]{}
	a.cmpTree.Open.Add("")
	a.cmpChoice.Clear()
	a.cmpStamp++
	a.rowSelected = -1

	base, cur := a.basePath, a.currentPath
	go func() {
		sum, rows, err := a.svc.CompareRoot(context.Background(), base, cur, true, a.filter == 2)
		a.update(func() {
			if gen != a.cmpGen {
				return
			}
			if a.mode != 0 {
				return
			}
			a.loading = false
			if err != nil {
				a.summary = nil
				a.errText = err.Error()
				return
			}
			a.summary = &sum
			a.cmpCache[""] = rows
			for _, r := range rows {
				a.cmpNodes[r.Path] = r
			}
			a.cmpStamp++
		})
	}()
}

func (a *App) startBrowse() {
	if a.currentPath == "" {
		return
	}
	if a.browseReady && a.browsePath == a.currentPath {
		return
	}
	a.browsePath = a.currentPath
	a.browseReady = false
	a.loading = true
	a.browseSeq++
	seq := a.browseSeq
	a.brTree = ui.OutlineState[string]{}
	a.brTree.Open.Add("")
	a.brChoice.Clear()
	a.brStamp++
	a.brCache = map[string][]browse.Node{}
	a.brNodes = map[string]browse.Node{}
	a.brLoading = map[string]bool{}
	a.brFailed = map[string]bool{}
	a.browseRoot = browse.Node{}
	a.rowSelected = -1

	path := a.currentPath
	go func() {
		root, err := a.svc.OpenBrowse(context.Background(), path)
		a.update(func() {
			if seq != a.browseSeq {
				return
			}
			if a.mode != 1 {
				return
			}
			a.loading = false
			if err != nil {
				a.errText = err.Error()
				return
			}
			a.browseRoot = root
			a.browseMeta = a.svc.BrowseMeta()
			a.brNodes[""] = root
			a.browseReady = true
		})
	}()
}

func (a *App) scan() {
	if a.scanning || a.drive == "" {
		return
	}
	drive := a.drive
	a.scanning = true
	a.errText = ""
	a.progress = ScanProgress{Message: "准备扫描…"}
	ctx, cancel := context.WithCancel(context.Background())
	a.cancel = cancel
	oldCurrent := a.currentPath

	go func() {
		var last time.Time
		info, err := a.svc.Scan(ctx, drive, func(p ScanProgress) {
			if p.Phase != "done" && time.Since(last) < 120*time.Millisecond {
				return
			}
			last = time.Now()
			a.update(func() { a.progress = p })
		})
		a.update(func() {
			a.scanning = false
			a.cancel = nil
			if err != nil {
				if !isCanceled(err) {
					a.errText = err.Error()
				}
				return
			}
			a.errText = ""
			a.removed = map[string]bool{}
			a.noticeText = ""
			a.cmpStamp++
			a.brStamp++
			a.loadSnapshots()
			a.currentPath = info.Path
			if oldCurrent != "" && oldCurrent != info.Path {
				a.basePath = oldCurrent
			}
			a.snapSelected = indexOfPath(a.snapshots, info.Path)
			if a.mode == 1 {
				a.startBrowse()
			} else {
				a.compare()
			}
		})
	}()
}

// pickDir asks for any directory and scans its subtree, for the last
// option of the drive picker.
func (a *App) pickDir() {
	paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
		Parent:    a.win,
		Title:     "选择要扫描的目录",
		Directory: true,
	})
	if err != nil {
		a.update(func() { a.errText = err.Error() })
		return
	}
	if len(paths) == 0 {
		return
	}
	a.update(func() { a.scanDir(paths[0]) })
}

func (a *App) scanDir(dir string) {
	if a.scanning || dir == "" {
		return
	}
	a.scanning = true
	a.errText = ""
	a.progress = ScanProgress{Message: "准备扫描…"}
	ctx, cancel := context.WithCancel(context.Background())
	a.cancel = cancel
	oldCurrent := a.currentPath

	go func() {
		var last time.Time
		info, err := a.svc.ScanDir(ctx, dir, func(p ScanProgress) {
			if p.Phase != "done" && time.Since(last) < 120*time.Millisecond {
				return
			}
			last = time.Now()
			a.update(func() { a.progress = p })
		})
		a.update(func() {
			a.scanning = false
			a.cancel = nil
			if err != nil {
				if !isCanceled(err) {
					a.errText = err.Error()
				}
				return
			}
			a.errText = ""
			a.removed = map[string]bool{}
			a.noticeText = ""
			a.cmpStamp++
			a.brStamp++
			if info.Drive != "" && info.Drive != a.drive {
				a.drive = info.Drive
				a.syncDriveChoice()
			}
			a.loadSnapshots()
			a.currentPath = info.Path
			if oldCurrent != "" && oldCurrent != info.Path {
				a.basePath = oldCurrent
			}
			a.snapSelected = indexOfPath(a.snapshots, info.Path)
			if a.mode == 1 {
				a.startBrowse()
			} else {
				a.compare()
			}
		})
	}()
}

// syncDriveChoice points the drive picker at a.drive after a directory scan
// switched volumes.
func (a *App) syncDriveChoice() {
	for _, v := range a.volumes {
		if strings.EqualFold(v.Letter, a.drive) {
			a.driveChoice = a.driveOption(v)
			return
		}
	}
}

func (a *App) chosenSnapshotPaths() []string {
	out := make([]string, 0, 1)
	for p := range a.snapChoice.All() {
		if hasPath(a.snapshots, p) {
			out = append(out, p)
		}
	}
	if len(out) == 0 && a.snapSelected >= 0 && a.snapSelected < len(a.snapshots) {
		out = append(out, a.snapshots[a.snapSelected].Path)
	}
	return out
}

func (a *App) deleteSelected() {
	a.deleteSnapshots(a.chosenSnapshotPaths())
}

func (a *App) deleteSnapshots(paths []string) {
	if len(paths) == 0 {
		return
	}
	removed := map[string]bool{}
	for _, path := range paths {
		if err := a.svc.DeleteSnapshot(context.Background(), path); err != nil {
			a.errText = err.Error()
			continue
		}
		removed[path] = true
		a.snapChoice.Remove(path)
	}
	a.deleteArmed = false
	if removed[a.currentPath] {
		a.currentPath = ""
	}
	if removed[a.basePath] {
		a.basePath = ""
	}
	a.loadSnapshots()
	if a.mode == 1 {
		a.startBrowse()
	} else if a.canCompare() {
		a.compare()
	}
}

// confirmDeleteSnapshots asks before deleting snapshot files, which cannot be
// restored.
func (a *App) confirmDeleteSnapshots(paths []string) {
	if len(paths) == 0 {
		return
	}
	message := a.t("删除快照？")
	detail := paths[0] + "\n\n" + a.t("快照文件会被永久删除，此操作无法恢复。")
	if len(paths) > 1 {
		message = fmt.Sprintf(a.t("删除 %d 份快照？"), len(paths))
		detail = a.t("所选快照文件会被永久删除，此操作无法恢复。")
	}
	res, err := mygo.Dialog.Message(mygo.MessageOptions{
		Parent:             a.win,
		Type:               mygo.MessageWarning,
		Message:            message,
		Detail:             detail,
		Buttons:            []string{a.t("取消"), a.t("删除")},
		DestructiveButtons: []int{1},
		DefaultButton:      0,
		CancelButton:       0,
	})
	if err != nil || res.Button != 1 {
		return
	}
	a.deleteSnapshots(paths)
}

// snapMenu is the context menu of a snapshot row.
func (a *App) snapMenu(m *ui.Menu, path string) {
	if m.Item(a.t("设为基准")).Chosen() {
		a.basePath = path
		if a.currentPath == a.basePath {
			for _, s := range a.snapshots {
				if s.Path != a.basePath {
					a.currentPath = s.Path
					break
				}
			}
		}
	}
	if m.Item(a.t("设为当前")).Chosen() {
		a.currentPath = path
		a.snapSelected = indexOfPath(a.snapshots, path)
		if a.mode == 1 {
			a.startBrowse()
		}
	}
	m.Separator()
	if m.Item(a.t("删除")).Danger().Chosen() {
		go a.confirmDeleteSnapshots([]string{path})
	}
}

// loadSnapshots refreshes the list and keeps the selections valid.
func (a *App) loadSnapshots() {
	list, err := a.svc.Snapshots(a.drive)
	if err != nil {
		a.errText = err.Error()
	}
	a.snapshots = list
	a.summary = nil
	a.browseReady = false
	a.browseSeq++
	a.svc.CloseSession()
	a.svc.CloseBrowse()

	if !hasPath(list, a.currentPath) {
		if len(list) > 0 {
			a.currentPath = list[0].Path
		} else {
			a.currentPath = ""
		}
	}
	if !hasPath(list, a.basePath) || a.basePath == a.currentPath {
		a.basePath = ""
		if len(list) > 1 {
			a.basePath = list[1].Path
		}
	}
	a.snapSelected = indexOfPath(list, a.currentPath)
}

func (a *App) summaryFresh() bool {
	return a.summary != nil && a.summary.OldPath == a.basePath && a.summary.NewPath == a.currentPath
}

func (a *App) canCompare() bool {
	return a.basePath != "" && a.currentPath != "" && a.basePath != a.currentPath
}

func (a *App) driveOptions() []string {
	out := make([]string, 0, len(a.volumes)+1)
	for _, v := range a.volumes {
		out = append(out, a.driveOption(v))
	}
	out = append(out, a.t(specifyDirLabel))
	return out
}

func (a *App) driveOption(v ntfs.Volume) string {
	label := v.Label
	if label == "" {
		label = a.t("本地磁盘")
	}
	return fmt.Sprintf("%s: %s", v.Letter, label)
}

func (a *App) snapshotOptions() ([]string, []string) {
	labels := make([]string, 0, len(a.snapshots))
	paths := make([]string, 0, len(a.snapshots))
	for _, s := range a.snapshots {
		labels = append(labels, s.ScannedAt.Format("2006-01-02 15:04:05"))
		paths = append(paths, s.Path)
	}
	return labels, paths
}

func driveOf(label string) string {
	label = strings.TrimSpace(label)
	if len(label) >= 1 && label[0] >= 'A' && label[0] <= 'Z' {
		return string(label[0])
	}
	return ""
}

func labelOf(labels, paths []string, path string) string {
	for i, p := range paths {
		if p == path {
			return labels[i]
		}
	}
	if len(labels) > 0 {
		return labels[0]
	}
	return ""
}

func pathOf(paths, labels []string, label string) string {
	for i, l := range labels {
		if l == label {
			return paths[i]
		}
	}
	return ""
}

func hasPath(list []store.Info, path string) bool {
	return indexOfPath(list, path) >= 0
}

func indexOfPath(list []store.Info, path string) int {
	if path == "" {
		return -1
	}
	for i, s := range list {
		if s.Path == path {
			return i
		}
	}
	return -1
}

func sizeOfSnapshot(s store.Info) int64 {
	if s.ActualRecorded {
		return s.ActualTotal
	}
	return s.TotalSize
}

func sizeOfNode(n browse.Node) int64 {
	if n.Actual >= 0 {
		return n.Actual
	}
	return n.Size
}

func percentOf(part, total int64) string {
	if total <= 0 || part <= 0 {
		return "0%"
	}
	v := float64(part) * 100 / float64(total)
	if v >= 10 {
		return fmt.Sprintf("%.0f%%", v)
	}
	if v >= 1 {
		return fmt.Sprintf("%.1f%%", v)
	}
	if v < 0.1 {
		return "<0.1%"
	}
	return fmt.Sprintf("%.1f%%", v)
}

func isCanceled(err error) bool {
	return err != nil && strings.Contains(err.Error(), "取消")
}

func kindOf(delta int64) string {
	switch {
	case delta > 0:
		return "grew"
	case delta < 0:
		return "shrank"
	default:
		return "unchanged"
	}
}

func deltaColor(t *ui.Theme, n int64) ui.Color {
	switch {
	case n > 0:
		return t.Danger
	case n < 0:
		return t.Success
	default:
		return t.TextMuted
	}
}

// freeColor colors a change of free space: more room is good.
func freeColor(t *ui.Theme, n int64) ui.Color {
	switch {
	case n > 0:
		return t.Success
	case n < 0:
		return t.Danger
	default:
		return t.TextMuted
	}
}

func leafName(name string) string {
	name = strings.TrimRight(name, `\`)
	if i := strings.LastIndex(name, `\`); i >= 0 && i+1 < len(name) {
		return name[i+1:]
	}
	return name
}

func labelIndex(labels []string, label string, fallback int) int {
	for i, l := range labels {
		if l == label {
			return i
		}
	}
	return fallback
}

func parentPath(p string) string {
	p = strings.Trim(p, `\`)
	if i := strings.LastIndex(p, `\`); i >= 0 {
		return p[:i]
	}
	return ""
}

// fitTreeHeight sizes a tree to fill the space left below it: the window
// height minus its top (from the previous frame, so error, progress and card
// panels above it are accounted for) and the body's bottom padding.
func (a *App) fitTreeHeight(c *ui.Context, tbl ui.Element, top *float32) float32 {
	if b := tbl.Bounds(); b.H > 0 {
		*top = b.Y
	}
	_, wh := c.Size()
	h := wh - *top - 16
	if h < 160 {
		h = 160
	}
	return h
}

func fmtTime(sec int64) string {
	if sec <= 0 {
		return "—"
	}
	return time.Unix(sec, 0).Format("2006-01-02 15:04")
}

func fmtBytes(n int64) string {
	if n == 0 {
		return "0 B"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	units := []string{"B", "KB", "MB", "GB", "TB", "PB"}
	v := float64(n)
	i := 0
	for v >= 1024 && i < len(units)-1 {
		v /= 1024
		i++
	}
	var s string
	if i == 0 {
		s = fmt.Sprintf("%d %s", n, units[i])
	} else {
		s = fmt.Sprintf("%.1f %s", v, units[i])
	}
	if neg {
		return "-" + s
	}
	return s
}

func fmtSigned(n int64) string {
	if n > 0 {
		return "+" + fmtBytes(n)
	}
	return fmtBytes(n)
}

func fmtCount(n int64) string {
	s := fmt.Sprintf("%d", n)
	if len(s) <= 3 {
		return s
	}
	start := len(s) % 3
	if start == 0 {
		start = 3
	}
	var b strings.Builder
	b.WriteString(s[:start])
	for i := start; i < len(s); i += 3 {
		b.WriteByte(',')
		b.WriteString(s[i : i+3])
	}
	return b.String()
}

func fmtMillis(ms int64) string {
	if ms < 1000 {
		return fmt.Sprintf("%d ms", ms)
	}
	return fmt.Sprintf("%.1f s", float64(ms)/1000)
}
