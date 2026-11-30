//go:build windows

// Package ntfs reads the NTFS Master File Table of a mounted volume and turns
// it into a flat, parent-linked list of files and folders.
//
// Reading $MFT is the only scan strategy: it requires an elevated process and
// an NTFS volume root, and returns every record on the volume in one pass.
package ntfs

import (
	"fmt"
	"os"
	"strings"

	"golang.org/x/sys/windows"
)

// Volume describes a mounted NTFS volume.
type Volume struct {
	Letter     string `json:"letter"`
	Root       string `json:"root"`
	Label      string `json:"label"`
	FileSystem string `json:"fileSystem"`
	TotalBytes uint64 `json:"totalBytes"`
	FreeBytes  uint64 `json:"freeBytes"`
}

// IsElevated reports whether the process runs with administrator rights.
// Reading a raw volume handle needs them.
func IsElevated() bool {
	return windows.GetCurrentProcessToken().IsElevated()
}

// Volumes lists mounted NTFS volumes. Other file systems cannot be MFT-scanned
// and are left out.
func Volumes() []Volume {
	mask, err := windows.GetLogicalDrives()
	if err != nil {
		return nil
	}
	out := make([]Volume, 0, 8)
	for i := 0; i < 26; i++ {
		if mask&(1<<uint(i)) == 0 {
			continue
		}
		letter := string(rune('A' + i))
		root := letter + `:\`
		vol, ok := volumeInfo(letter, root)
		if ok && strings.EqualFold(vol.FileSystem, "NTFS") {
			out = append(out, vol)
		}
	}
	return out
}

func volumeInfo(letter, root string) (Volume, bool) {
	rootPtr, err := windows.UTF16PtrFromString(root)
	if err != nil {
		return Volume{}, false
	}

	var label [261]uint16
	var fsName [64]uint16
	var serial, maxComponent, fsFlags uint32
	if err := windows.GetVolumeInformation(
		rootPtr,
		&label[0], uint32(len(label)),
		&serial, &maxComponent, &fsFlags,
		&fsName[0], uint32(len(fsName)),
	); err != nil {
		return Volume{}, false
	}

	vol := Volume{
		Letter:     letter,
		Root:       root,
		Label:      windows.UTF16ToString(label[:]),
		FileSystem: windows.UTF16ToString(fsName[:]),
	}

	var freeToCaller, total, free uint64
	if err := windows.GetDiskFreeSpaceEx(rootPtr, &freeToCaller, &total, &free); err == nil {
		vol.TotalBytes = total
		vol.FreeBytes = free
	}
	return vol, true
}

// OpenVolume opens the raw device of a drive, e.g. \\.\C:. The returned file
// supports ReadAt at arbitrary byte offsets.
func OpenVolume(letter string) (*os.File, error) {
	letter = strings.TrimSuffix(strings.TrimSuffix(strings.ToUpper(letter), ":"), `\`)
	if len(letter) != 1 || letter[0] < 'A' || letter[0] > 'Z' {
		return nil, fmt.Errorf("无效的盘符：%q", letter)
	}
	path := `\\.\` + letter + ":"
	pathPtr, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	h, err := windows.CreateFile(
		pathPtr,
		windows.GENERIC_READ,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil,
		windows.OPEN_EXISTING,
		0,
		0,
	)
	if err != nil {
		if err == windows.ERROR_ACCESS_DENIED {
			return nil, fmt.Errorf("没有权限读取 %s：请以管理员身份运行", path)
		}
		return nil, fmt.Errorf("打开 %s 失败：%w", path, err)
	}
	return os.NewFile(uintptr(h), path), nil
}

// FreeBytes returns the free space of a mounted volume root such as C:\.
func FreeBytes(root string) int64 {
	rootPtr, err := windows.UTF16PtrFromString(root)
	if err != nil {
		return 0
	}
	var freeToCaller, total, free uint64
	if err := windows.GetDiskFreeSpaceEx(rootPtr, &freeToCaller, &total, &free); err != nil {
		return 0
	}
	if free > 1<<62 {
		return 0
	}
	return int64(free)
}
