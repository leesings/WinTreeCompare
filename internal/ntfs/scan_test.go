//go:build windows

package ntfs

import (
	"bytes"
	"encoding/binary"
	"errors"
	"path/filepath"
	"testing"

	"wintreecompare/internal/snapshot"
)

const (
	testCluster   = 512
	testRecSize   = 1024
	testMFTLCN    = 4
	testRecCount  = 9
	testImageSize = 64 << 10
)

func buildTestImage(t *testing.T) []byte {
	t.Helper()
	img := make([]byte, testImageSize)

	copy(img[3:11], "NTFS    ")
	binary.LittleEndian.PutUint16(img[0x0B:], testCluster)
	img[0x0D] = 1
	binary.LittleEndian.PutUint64(img[0x30:], testMFTLCN)
	img[0x40] = 0xF6 // -10 -> record size 1 << 10
	img[0x1FE] = 0x55
	img[0x1FF] = 0xAA

	// Record 0: $MFT itself, with the runlist 18 clusters at LCN 4.
	r0 := newRecBuilder(testRecSize, 0x38)
	tableBytes := int64(testRecCount * testRecSize)
	r0.addNonResident(attrData, []byte{0x11, 0x12, 0x04, 0x00}, tableBytes, tableBytes)
	rec0 := r0.finish()
	applyUSA(rec0, testCluster)

	base := testMFTLCN * testCluster
	copy(img[base:], rec0)
	putRec := func(idx int, rec []byte) {
		applyUSA(rec, testCluster)
		copy(img[base+idx*testRecSize:], rec)
	}

	si := make([]byte, 0x30)
	binary.LittleEndian.PutUint64(si[0:], uint64(filetimeEpoch+1_600_000_000*10_000_000))
	binary.LittleEndian.PutUint64(si[0x10:], uint64(filetimeEpoch+1_700_000_000*10_000_000))

	// Root, record 5.
	r5 := newRecBuilderFlags(testRecSize, 0x38, recordInUse|recordDirectory)
	r5.addResident(attrStandardInformation, si)
	r5.addFileName(rootRecord, ".", fileAttrDirectory, 0)
	putRec(rootRecord, r5.finish())

	// hello.txt, record 6.
	r6 := newRecBuilder(testRecSize, 0x38)
	r6.addResident(attrStandardInformation, si)
	r6.addFileName(rootRecord, "hello.txt", 0, 5)
	r6.addResident(attrData, []byte("hello"))
	putRec(6, r6.finish())

	// sub, record 7.
	r7 := newRecBuilderFlags(testRecSize, 0x38, recordInUse|recordDirectory)
	r7.addResident(attrStandardInformation, si)
	r7.addFileName(rootRecord, "sub", fileAttrDirectory, 0)
	putRec(7, r7.finish())

	// world.bin inside sub, record 8.
	r8 := newRecBuilder(testRecSize, 0x38)
	r8.addResident(attrStandardInformation, si)
	r8.addFileName(7, "world.bin", 0, 10)
	r8.addResident(attrData, bytes.Repeat([]byte{7}, 10))
	putRec(8, r8.finish())

	return img
}

func TestScanSyntheticVolume(t *testing.T) {
	img := buildTestImage(t)
	dest := filepath.Join(t.TempDir(), "c.wtc")

	var phases []string
	meta, err := scanVolume(bytes.NewReader(img), "C", dest, 12345, true, Options{
		Progress: func(p Progress) { phases = append(phases, p.Phase) },
	})
	if err != nil {
		t.Fatal(err)
	}
	if meta.FileCount != 2 || meta.DirCount != 2 {
		t.Fatalf("counts = %d files, %d dirs", meta.FileCount, meta.DirCount)
	}
	if meta.TotalSize != 15 {
		t.Fatalf("total = %d, want 15", meta.TotalSize)
	}
	if !meta.ActualRecorded || meta.FreeSize != 12345 {
		t.Fatalf("meta = %+v", meta)
	}
	if len(phases) == 0 {
		t.Fatal("no progress reported")
	}

	r, err := snapshot.Open(dest)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()

	root := r.Children(1)
	if len(root) != 2 {
		t.Fatalf("root children = %v", root)
	}
	got := map[string]uint32{}
	for _, id := range root {
		name, err := r.Name(id)
		if err != nil {
			t.Fatal(err)
		}
		got[name] = id
	}
	if got["hello.txt"] == 0 || got["sub"] == 0 {
		t.Fatalf("root children = %v", got)
	}

	hello, _ := r.Get(got["hello.txt"])
	if hello.Size != 5 || hello.IsDir() || hello.Actual != 0 {
		t.Fatalf("hello = %+v", hello)
	}
	if hello.CTime != 1_600_000_000 || hello.MTime != 1_700_000_000 {
		t.Fatalf("hello times = %+v", hello)
	}
	sub, _ := r.Get(got["sub"])
	if !sub.IsDir() || sub.Size != 10 {
		t.Fatalf("sub = %+v", sub)
	}
	kids := r.Children(got["sub"])
	if len(kids) != 1 {
		t.Fatalf("sub children = %v", kids)
	}
	name, _ := r.Name(kids[0])
	if name != "world.bin" {
		t.Fatalf("sub child = %q", name)
	}
}

func TestScanSyntheticDirectory(t *testing.T) {
	img := buildTestImage(t)
	dest := filepath.Join(t.TempDir(), "sub.wtc")

	meta, err := scanVolumeAt(bytes.NewReader(img), "C", `C:\sub`, dest, 12345, true, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if meta.Root != `C:\sub` || meta.FileCount != 1 || meta.DirCount != 1 || meta.TotalSize != 10 {
		t.Fatalf("meta = %+v", meta)
	}

	r, err := snapshot.Open(dest)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	ids := r.Children(1)
	if len(ids) != 1 {
		t.Fatalf("children = %v", ids)
	}
	name, _ := r.Name(ids[0])
	if name != "world.bin" {
		t.Fatalf("name = %q", name)
	}

	if _, err := scanVolumeAt(bytes.NewReader(img), "C", `C:\missing`, dest, 0, true, Options{}); err == nil {
		t.Fatal("expected a missing directory error")
	}
}

func TestScanCanceled(t *testing.T) {
	img := buildTestImage(t)
	dest := filepath.Join(t.TempDir(), "c.wtc")
	_, err := scanVolume(bytes.NewReader(img), "C", dest, 0, true, Options{
		Canceled: func() bool { return true },
	})
	if !errors.Is(err, ErrCanceled) {
		t.Fatalf("err = %v, want ErrCanceled", err)
	}
}
