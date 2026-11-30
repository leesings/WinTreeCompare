package snapshot

import (
	"encoding/binary"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestWriteReadV2(t *testing.T) {
	path := filepath.Join(t.TempDir(), "a.wtc")
	entries := []Entry{
		{Name: "", Flags: FlagDirectory, FirstChild: 2, Size: 30, Actual: -1, MTime: 100, CTime: 50},
		{Name: "a.txt", Parent: 1, Size: 30, Actual: 4096, MTime: 200, CTime: 60},
	}
	meta := Meta{Drive: "C", Root: `C:\`, ScannedAt: time.Now(), TotalSize: 30, ActualRecorded: true, ActualTotal: 4096}
	if err := Write(path, meta, entries); err != nil {
		t.Fatal(err)
	}
	r, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	if r.Count() != 2 {
		t.Fatalf("count = %d", r.Count())
	}
	e, _ := r.Get(2)
	if e.Size != 30 || e.Actual != 4096 || e.CTime != 60 || e.MTime != 200 {
		t.Fatalf("entry = %+v", e)
	}
	name, _ := r.Name(2)
	if name != "a.txt" {
		t.Fatalf("name = %q", name)
	}
	if r.Meta.Format != formatVersion {
		t.Fatalf("format = %d", r.Meta.Format)
	}
}

// TestReadV1 checks that snapshots written before creation times existed still
// open, with an empty creation time.
func TestReadV1(t *testing.T) {
	path := filepath.Join(t.TempDir(), "old.wtc")
	meta := Meta{Format: 1, Drive: "C", Root: `C:\`, ScannedAt: time.Now(), TotalSize: 10}
	mb, _ := json.Marshal(meta)
	names := []byte("old.txt")

	hdr := make([]byte, headerSize)
	copy(hdr[0:8], magic)
	binary.LittleEndian.PutUint32(hdr[8:], 1)
	binary.LittleEndian.PutUint32(hdr[12:], 1)
	binary.LittleEndian.PutUint32(hdr[16:], uint32(len(mb)))
	binary.LittleEndian.PutUint64(hdr[20:], uint64(len(names)))

	entry := make([]byte, entrySizeV1)
	binary.LittleEndian.PutUint32(entry[0:], 0) // name offset
	binary.LittleEndian.PutUint16(entry[4:], uint16(len(names)))
	binary.LittleEndian.PutUint64(entry[24:], 10)
	binary.LittleEndian.PutUint64(entry[32:], ^uint64(0)) // Actual -1
	binary.LittleEndian.PutUint64(entry[40:], 123)

	var buf []byte
	buf = append(buf, hdr...)
	buf = append(buf, mb...)
	buf = append(buf, make([]byte, pad8(len(mb)))...)
	buf = append(buf, entry...)
	buf = append(buf, names...)
	if err := os.WriteFile(path, buf, 0o644); err != nil {
		t.Fatal(err)
	}

	r, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	e, _ := r.Get(1)
	if e.Size != 10 || e.MTime != 123 || e.CTime != 0 || e.Actual != -1 {
		t.Fatalf("entry = %+v", e)
	}
	name, _ := r.Name(1)
	if name != "old.txt" {
		t.Fatalf("name = %q", name)
	}
}
