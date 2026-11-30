package main

import "testing"

func TestIsWindowsSystem(t *testing.T) {
	for _, name := range []string{"$MFT", "$Bitmap", "swapfile.sys", "hiberfil.sys", "pagefile.sys", "$RECYCLE.BIN", "System Volume Information"} {
		if !isWindowsSystem(name) {
			t.Errorf("%q should be a system entry", name)
		}
	}
	for _, name := range []string{"a.dll", "Windows", "Program Files", "cache-06"} {
		if isWindowsSystem(name) {
			t.Errorf("%q should not be a system entry", name)
		}
	}
}

func TestFilterProtected(t *testing.T) {
	a := &App{blockSystemDelete: true}
	kept, blocked := a.filterProtected([]string{"Users\\a.txt", "$MFT", "swapfile.sys"})
	if blocked != 2 || len(kept) != 1 || kept[0] != "Users\\a.txt" {
		t.Fatalf("kept %v blocked %d", kept, blocked)
	}
	a.blockSystemDelete = false
	kept, blocked = a.filterProtected([]string{"$MFT"})
	if blocked != 0 || len(kept) != 1 {
		t.Fatalf("protection off should keep all: kept %v blocked %d", kept, blocked)
	}
}
