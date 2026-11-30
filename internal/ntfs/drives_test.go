//go:build windows

package ntfs

import "testing"

func TestVolumesAndOpen(t *testing.T) {
	vols := Volumes()
	for _, v := range vols {
		t.Logf("%s: %s %s total=%d free=%d", v.Letter, v.Label, v.FileSystem, v.TotalBytes, v.FreeBytes)
	}
	if len(vols) == 0 {
		t.Skip("no NTFS volumes on this machine")
	}

	f, err := OpenVolume(vols[0].Letter)
	if err != nil {
		t.Logf("OpenVolume: %v (elevated=%v)", err, IsElevated())
		return
	}
	defer f.Close()
	boot := make([]byte, 512)
	if _, err := f.ReadAt(boot, 0); err != nil {
		t.Fatalf("read boot sector: %v", err)
	}
	if _, err := ParseBoot(boot); err != nil {
		t.Fatalf("parse boot: %v", err)
	}
}
