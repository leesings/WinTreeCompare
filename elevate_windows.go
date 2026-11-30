//go:build windows

package main

import (
	"os"

	"golang.org/x/sys/windows"
)

// relaunchElevated starts this executable again with a UAC prompt. It reports
// whether the elevated process was started; when the user declines the prompt
// it returns false and the app continues without administrator rights.
func relaunchElevated() bool {
	exe, err := os.Executable()
	if err != nil {
		return false
	}
	verb, err := windows.UTF16PtrFromString("runas")
	if err != nil {
		return false
	}
	file, err := windows.UTF16PtrFromString(exe)
	if err != nil {
		return false
	}
	err = windows.ShellExecute(0, verb, file, nil, nil, windows.SW_SHOWNORMAL)
	return err == nil
}
