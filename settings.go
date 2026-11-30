package main

import (
	"encoding/json"
	"os"
	"path/filepath"

	"github.com/egoist/mygo"

	"wintreecompare/internal/store"
)

// appSettings is what the settings dialog persists.
type appSettings struct {
	Lang              string `json:"lang"`  // "zh" | "en"
	Theme             string `json:"theme"` // "system" | "light" | "dark"
	BlockSystemDelete bool   `json:"blockSystemDelete"`
}

func settingsPath() string { return filepath.Join(store.Dir(), "settings.json") }

func loadSettings() appSettings {
	// Protection against deleting Windows' own files is on by default, and
	// only an explicit false in the saved file turns it off.
	s := appSettings{BlockSystemDelete: true}
	if b, err := os.ReadFile(settingsPath()); err == nil {
		_ = json.Unmarshal(b, &s)
	}
	return s
}

func (a *App) saveSettings() {
	s := appSettings{Lang: langCodes[a.lang], Theme: themeCodes[a.theme], BlockSystemDelete: a.blockSystemDelete}
	_ = os.MkdirAll(store.Dir(), 0o755)
	if b, err := json.MarshalIndent(s, "", "  "); err == nil {
		_ = os.WriteFile(settingsPath(), b, 0o644)
	}
}

var langCodes = []string{"zh", "en"}
var themeCodes = []string{"system", "light", "dark"}

func langIndexOf(code string) int {
	if code == "en" {
		return 1
	}
	return 0
}

func themeIndexOf(code string) int {
	switch code {
	case "light":
		return 1
	case "dark":
		return 2
	}
	return 0
}

func themeSourceOf(i int) mygo.ThemeSource {
	switch i {
	case 1:
		return mygo.ThemeLight
	case 2:
		return mygo.ThemeDark
	}
	return mygo.ThemeSystem
}

// applyTheme pushes the chosen appearance to the framework.
func (a *App) applyTheme() { mygo.Theme.SetSource(themeSourceOf(a.theme)) }

// t translates a Chinese source string to the current language. Unknown
// strings fall back to the source, which stays Chinese.
func (a *App) t(s string) string {
	if a.lang == 1 {
		if en, ok := enText[s]; ok {
			return en
		}
	}
	return s
}

// loc translates each of a set of labels, as for Select and Segmented.
func (a *App) loc(xs []string) []string {
	out := make([]string, len(xs))
	for i, s := range xs {
		out[i] = a.t(s)
	}
	return out
}

// enText maps Chinese UI strings to English.
var enText = map[string]string{
	// Drive picker and filters.
	"指定任意目录…": "Choose any directory…",
	"本地磁盘":    "Local Disk",
	"不限":      "Any",
	"全部":      "All",
	"变大":      "Grew",
	"变小":      "Shrunk",

	// Sort labels.
	"变化量 大→小":  "Change high→low",
	"变化量 小→大":  "Change low→high",
	"名称 A→Z":   "Name A→Z",
	"名称 Z→A":   "Name Z→A",
	"修改时间 新→旧": "Modified new→old",
	"修改时间 旧→新": "Modified old→new",
	"新大小 大→小":  "New size high→low",
	"新大小 小→大":  "New size low→high",
	"大小 大→小":   "Size high→low",
	"大小 小→大":   "Size low→high",
	"创建时间 新→旧": "Created new→old",
	"创建时间 旧→新": "Created old→new",

	// Toolbar.
	"没有可用的 NTFS 卷": "No NTFS volumes available",
	"扫描":           "Scan",
	"管理员":          "Admin",
	"需要管理员":        "Admin required",
	"对比":           "Compare",
	"浏览":           "Browse",
	"设置":           "Settings",

	// Panels and loaders.
	"正在打开快照…": "Opening snapshot…",
	"读取中…":    "Loading…",
	"取消":      "Cancel",
	"关闭":      "Close",
	"重新扫描":    "Rescan",

	// Bars.
	"基准":   "Base",
	"当前":   "Current",
	"快照":   "Snapshot",
	"重新打开": "Reload",

	// Tree toolbars.
	"全部收起": "Collapse all",
	"最小变化": "Min change",
	"排序":   "Sort",

	// Summary cards.
	"展开汇总":     "Expand summary",
	"收起汇总":     "Collapse summary",
	"当前总量":     "Current total",
	"基准 ":      "Base ",
	"大小变化":     "Size change",
	"新 − 旧":    "New − Old",
	"可用空间变化":   "Free space change",
	"扫描时的盘符余量": "Volume free at scan",
	"范围":       "Scope",
	" 文件":      " files",
	" 目录 · ":   " dirs · ",
	"实际占用不可用":  "Actual size unavailable",
	"两份快照未都采集到分配大小，已回退为逻辑大小": "Both snapshots lack allocated size; showing logical size.",
	"总量":        "Total",
	"剩余空间":      "Free space",
	"文件":        "Files",
	"目录 ":       "Dirs ",
	"扫描时间":      "Scan time",
	"扫描 ":       "Scanned ",
	" 文件 · 当前 ": " files · current ",
	" · 变化 ":    " · change ",
	" · 可用空间 ":  " · free space ",
	"总量 ":       "Total ",
	" 文件 · ":    " files · ",
	" 目录 · 扫描 ": " dirs · scanned ",

	// Sidebar.
	"打开目录":                     "Open folder",
	"%s 文件 · %s 个目录":           "%s files · %s folders",
	"%s 总量 · 扫描用时 %s":          "%s total · scan time %s",
	"扫描路径：":                    "Scan path: ",
	"已选 %d 份快照（Ctrl/Shift 多选）": "%d snapshots selected (Ctrl/Shift)",
	"设为基准":                     "Set as base",
	"设为当前":                     "Set as current",
	"删除":                       "Delete",
	"确认删除（%d）":                 "Delete (%d)",
	"删除选中（%d）":                 "Delete %d selected",
	"点击下方快照查看详情":               "Select a snapshot below for details",
	"当前盘符还没有快照。":               "No snapshots for this volume yet.",
	"时间":                       "Time",
	"%s 文件":                    "%s files",
	"扫描后快照会显示在这里。":             "Snapshots appear here after a scan.",

	// Footer and reward.
	"请作者喝杯饮料": "Buy the author a drink",
	"去赞赏":     "Support",
	"点 Star":  "Star",
	"项目免费开源。如果它帮到了你，可以请作者喝杯饮料。":  "Free and open source. If it helps, buy the author a drink.",
	"项目免费开源。如果它帮到了你，可以扫码赞赏支持作者。": "Free and open source. If it helps, scan to support the author.",
	"支付宝": "Alipay",
	"微信":  "WeChat",

	// Context menus.
	"在资源管理器中显示": "Show in Explorer",
	"移到回收站":     "Move to Recycle Bin",
	"快速删除…":     "Delete permanently…",

	// Settings dialog.
	"语言":       "Language",
	"主题":       "Theme",
	"系统默认":     "System",
	"亮色":       "Light",
	"暗色":       "Dark",
	"禁止删除系统文件": "Protect system files",
	"系统文件会以绿色名称标出，开启后无法删除或移到回收站。": "System files appear in green and cannot be deleted or moved to the Recycle Bin while this is on.",
	"已跳过 %d 个受保护的系统文件":            "Skipped %d protected system files",

	// Empty states.
	"还没有快照": "No snapshots yet",
	"选择一个 NTFS 盘符，点击「扫描」记录一份 $MFT 快照。再扫描一次后，两份快照会自动对比。": "Pick an NTFS volume and click Scan to record an $MFT snapshot. Scan again and the two are compared automatically.",
	"选择一份快照后点击「重新打开」":                       "Choose a snapshot, then click Reload",
	"浏览模式把单个快照展开成目录树，按大小排序，可以直接展开看里面是谁占地方。": "Browse expands one snapshot into a directory tree, sorted by size, so you can see what fills the disk.",
	"再扫描一次就能对比": "Scan again to compare",
	"已经有一份快照。等空间发生变化后再扫描一次，两份快照会自动对比。": "You already have one snapshot. Scan again after the space changes; the two are compared automatically.",
	"点击「对比」开始分析": "Click Compare to analyze",
	"已选好基准与当前快照，点击「对比」查看这段时间里谁变大了。红色变大，绿色变小。": "Base and current are chosen. Click Compare to see what grew. Red grew, green shrank.",
	"选择两份不同的快照": "Choose two different snapshots",
	"基准是较早的一份，当前是较新的一份。两份不能是同一份。":         "Base is the older one, current the newer. They cannot be the same.",
	"读取 $MFT 需要管理员权限：请关闭程序，右键「以管理员身份运行」。": "Reading $MFT needs admin rights: close the app and run it as administrator.",

	// Tree table headers.
	"名称":   "Name",
	"修改时间": "Modified",
	"旧":    "Old",
	"新":    "New",
	"变化":   "Change",
	"创建时间": "Created",
	"大小":   "Size",
	"占比":   "Share",
	"类型":   "Kind",
	"目录":   "Folder",
	"链接":   "Link",
	"已删除":  "deleted",
	"Windows 内置系统文件，请勿删除": "Windows system file — do not delete",

	// Dialogs.
	"彻底删除？":      "Delete permanently?",
	"删除快照？":      "Delete snapshot?",
	"彻底删除 %d 项？": "Delete %d items permanently?",
	"删除 %d 份快照？": "Delete %d snapshots?",
	"目录会连同其中的所有内容一起删除，此操作无法恢复。":   "The folder and all its contents will be deleted permanently. This cannot be undone.",
	"所选项目会连同其中的所有内容一起删除，此操作无法恢复。": "The selected items and all their contents will be deleted permanently. This cannot be undone.",
	"快照文件会被永久删除，此操作无法恢复。":         "The snapshot file will be permanently deleted. This cannot be undone.",
	"所选快照文件会被永久删除，此操作无法恢复。":       "The selected snapshot files will be permanently deleted. This cannot be undone.",
}
