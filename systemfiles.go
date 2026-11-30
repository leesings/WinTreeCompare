package main

import "strings"

// windowsSystemNames are Windows' own files and folders, mostly hidden
// volume metadata and paging files that a cleanup or delete action must
// not touch. Names are compared case-insensitively.
var windowsSystemNames = map[string]bool{
	// NTFS volume metadata in the root.
	"$mft":         true,
	"$mftmirr":     true,
	"$logfile":     true,
	"$volume":      true,
	"$attrdef":     true,
	"$bitmap":      true,
	"$boot":        true,
	"$badclus":     true,
	"$secure":      true,
	"$upcase":      true,
	"$extend":      true,
	"$deleted":     true,
	"$recycle.bin": true,

	// Paging, hibernation and crash dumps.
	"pagefile.sys":      true,
	"swapfile.sys":      true,
	"hiberfil.sys":      true,
	"dumpstack.log":     true,
	"dumpstack.log.tmp": true,
	"memory.dmp":        true,

	// Boot files.
	"bootmgr":      true,
	"bootnxt":      true,
	"bootsect.bak": true,
	"bootmgr.efi":  true,
	"bootmgfw.efi": true,
	"ntldr":        true,
	"ntdetect.com": true,

	// Protected folders created by Windows.
	"system volume information": true,
	"$winreagent":               true,
	"$sysreset":                 true,
	"$windows.~bt":              true,
	"$windows.~ws":              true,
	"$windows.~ls":              true,
	"config.msi":                true,
	"recovery":                  true,
	"documents and settings":    true,
}

// isWindowsSystem reports whether name is a Windows built-in system file or
// folder, which the tree marks to prevent accidental deletion.
func isWindowsSystem(name string) bool {
	return windowsSystemNames[strings.ToLower(strings.TrimSpace(name))]
}

// anyProtected reports whether delete protection is on and any of paths is a
// Windows system entry, so a delete action must be refused.
func (a *App) anyProtected(paths []string) bool {
	if !a.blockSystemDelete {
		return false
	}
	for _, p := range paths {
		if isWindowsSystem(leafName(p)) {
			return true
		}
	}
	return false
}

// filterProtected drops the Windows system entries from paths when delete
// protection is on, returning the rest and how many it skipped.
func (a *App) filterProtected(paths []string) (kept []string, blocked int) {
	if !a.blockSystemDelete {
		return paths, 0
	}
	for _, p := range paths {
		if isWindowsSystem(leafName(p)) {
			blocked++
			continue
		}
		kept = append(kept, p)
	}
	return kept, blocked
}
