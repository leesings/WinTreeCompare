//go:build windows

package ntfs

import (
	"encoding/binary"
	"testing"
)

func TestDecodeRunlist(t *testing.T) {
	// Two runs: 3 clusters at LCN 100, then 2 clusters at LCN 150.
	data := []byte{
		0x11, 0x03, 0x64, // len 3, offset +100
		0x11, 0x02, 0x32, // len 2, offset +50
		0x00,
	}
	runs := DecodeRunlist(data, 4096)
	if len(runs) != 2 {
		t.Fatalf("got %d runs", len(runs))
	}
	if runs[0].LCN != 100 || runs[0].Length != 3*4096 {
		t.Fatalf("run0 = %+v", runs[0])
	}
	if runs[1].LCN != 150 || runs[1].Length != 2*4096 {
		t.Fatalf("run1 = %+v", runs[1])
	}
}

type recBuilder struct {
	rec []byte
	off int
}

func newRecBuilder(size, firstAttr int) *recBuilder {
	return newRecBuilderFlags(size, firstAttr, recordInUse)
}

func newRecBuilderFlags(size, firstAttr int, flags uint16) *recBuilder {
	r := &recBuilder{rec: make([]byte, size), off: firstAttr}
	copy(r.rec[0:4], "FILE")
	binary.LittleEndian.PutUint16(r.rec[0x14:], uint16(firstAttr))
	binary.LittleEndian.PutUint16(r.rec[0x16:], flags)
	return r
}

func (b *recBuilder) addResident(atype uint32, content []byte) {
	alen := align8(0x18 + len(content))
	hdr := b.rec[b.off : b.off+alen]
	binary.LittleEndian.PutUint32(hdr[0:], atype)
	binary.LittleEndian.PutUint32(hdr[4:], uint32(alen))
	binary.LittleEndian.PutUint16(hdr[0x10:], uint16(len(content)))
	binary.LittleEndian.PutUint16(hdr[0x14:], 0x18)
	copy(hdr[0x18:], content)
	b.off += alen
}

func (b *recBuilder) addNonResident(atype uint32, runlist []byte, alloc, real int64) {
	alen := align8(0x40 + len(runlist))
	hdr := b.rec[b.off : b.off+alen]
	binary.LittleEndian.PutUint32(hdr[0:], atype)
	binary.LittleEndian.PutUint32(hdr[4:], uint32(alen))
	hdr[8] = 1
	binary.LittleEndian.PutUint16(hdr[0x20:], 0x40)
	binary.LittleEndian.PutUint64(hdr[0x28:], uint64(alloc))
	binary.LittleEndian.PutUint64(hdr[0x30:], uint64(real))
	copy(hdr[0x40:], runlist)
	b.off += alen
}

// addFileName appends a $FILE_NAME attribute.
func (b *recBuilder) addFileName(parent uint32, name string, attrs uint32, real int64) {
	fn := make([]byte, 0x42+2*len(name))
	binary.LittleEndian.PutUint64(fn[0:], uint64(parent))
	binary.LittleEndian.PutUint64(fn[0x30:], uint64(real))
	binary.LittleEndian.PutUint32(fn[0x38:], attrs)
	fn[0x40] = byte(len(name))
	fn[0x41] = nsWin32
	for i := 0; i < len(name); i++ {
		binary.LittleEndian.PutUint16(fn[0x42+i*2:], uint16(name[i]))
	}
	b.addResident(attrFileName, fn)
}

func (b *recBuilder) finish() []byte {
	binary.LittleEndian.PutUint32(b.rec[b.off:], 0xFFFFFFFF)
	binary.LittleEndian.PutUint16(b.rec[0x04:], 0x30)
	binary.LittleEndian.PutUint16(b.rec[0x06:], 3)
	binary.LittleEndian.PutUint16(b.rec[0x30:], 0x0001)
	for s := 0; s < 2; s++ {
		end := (s + 1) * 512
		binary.LittleEndian.PutUint16(b.rec[0x32+s*2:], binary.LittleEndian.Uint16(b.rec[end-2:]))
		binary.LittleEndian.PutUint16(b.rec[end-2:], 0x0001)
	}
	return b.rec
}

func align8(n int) int { return (n + 7) &^ 7 }

func TestParseRecordNonResidentFile(t *testing.T) {
	b := newRecBuilder(1024, 0x38)
	si := make([]byte, 0x30)
	b.addResident(attrStandardInformation, si)
	b.addFileName(5, "big.bin", 0, 5000)
	// One cluster at LCN 100.
	b.addNonResident(attrData, []byte{0x11, 0x01, 0x64, 0x00}, 4096, 5000)

	rec := b.finish()
	applyUSA(rec, 512)
	p := newParser(16, 4096)
	p.parseRecord(rec, 9)

	s := p.slots[9]
	if s.size != 5000 {
		t.Fatalf("size = %d, want 5000", s.size)
	}
	if s.actual != 4096 || s.src != srcAlloc {
		t.Fatalf("actual = %d src = %d, want alloc 4096", s.actual, s.src)
	}
}

func TestParseRecordResidentFile(t *testing.T) {
	b := newRecBuilder(1024, 0x38)

	si := make([]byte, 0x30)
	filetime := uint64(filetimeEpoch + 1_700_000_000*10_000_000)
	binary.LittleEndian.PutUint64(si[0:], filetimeEpoch+1_600_000_000*10_000_000)
	binary.LittleEndian.PutUint64(si[0x10:], filetime)
	b.addResident(attrStandardInformation, si)

	fn := make([]byte, 0x42+2*7)
	binary.LittleEndian.PutUint64(fn[0:], 5)
	binary.LittleEndian.PutUint64(fn[0x30:], 4096)
	fn[0x40] = 7
	fn[0x41] = nsWin32
	name := "abc.txt"
	for i := 0; i < len(name); i++ {
		binary.LittleEndian.PutUint16(fn[0x42+i*2:], uint16(name[i]))
	}
	b.addResident(attrFileName, fn)

	data := []byte{1, 2, 3, 4, 5}
	b.addResident(attrData, data)

	rec := b.finish()
	applyUSA(rec, 512)
	p := newParser(16, 4096)
	p.parseRecord(rec, 9)

	s := p.slots[9]
	if s.flags&1 == 0 {
		t.Fatal("record not marked in use")
	}
	if s.size != 5 {
		t.Fatalf("size = %d, want 5", s.size)
	}
	if s.actual != 0 || s.src != srcResident {
		t.Fatalf("actual = %d src = %d, want resident 0", s.actual, s.src)
	}
	if s.mtime != 1_700_000_000 {
		t.Fatalf("mtime = %d", s.mtime)
	}
	if s.ctime != 1_600_000_000 {
		t.Fatalf("ctime = %d", s.ctime)
	}
	if len(p.edges) != 1 {
		t.Fatalf("edges = %d", len(p.edges))
	}
	e := p.edges[0]
	if e.parent != 5 || e.child != 9 || e.namespace != nsWin32 {
		t.Fatalf("edge = %+v", e)
	}
	if got := string(p.pool[e.nameOff : int(e.nameOff)+int(e.nameLen)]); got != "abc.txt" {
		t.Fatalf("name = %q", got)
	}
}
