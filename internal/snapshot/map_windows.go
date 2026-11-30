//go:build windows

package snapshot

import (
	"fmt"
	"os"
	"unsafe"

	"golang.org/x/sys/windows"
)

// mapFile maps path read-only into memory and returns a function that unmaps
// the view. The file handle is closed before returning; the mapping keeps the
// pages alive, and the operating system reclaims them under memory pressure.
func mapFile(path string) ([]byte, func(), error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, nil, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil, nil, err
	}
	size := st.Size()
	if size <= 0 {
		return nil, nil, fmt.Errorf("快照文件为空")
	}
	h, err := windows.CreateFileMapping(windows.Handle(f.Fd()), nil, windows.PAGE_READONLY, 0, 0, nil)
	if err != nil {
		return nil, nil, fmt.Errorf("映射快照失败：%w", err)
	}
	addr, err := windows.MapViewOfFile(h, windows.FILE_MAP_READ, 0, 0, 0)
	windows.CloseHandle(h)
	if err != nil {
		return nil, nil, fmt.Errorf("映射快照失败：%w", err)
	}
	data := unsafe.Slice((*byte)(unsafe.Pointer(addr)), int(size))
	return data, func() { _ = windows.UnmapViewOfFile(addr) }, nil
}
