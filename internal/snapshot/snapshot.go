// Package snapshot stores one MFT scan in a compact, random-access file.
//
// Layout:
//
//	header   32 bytes: magic, version, entry count, meta length, names length
//	meta     JSON, padded to 8 bytes
//	entries  count * 48 bytes
//	names    UTF-8 names referenced by the entries
//
// Entries are assigned ids 1..count in depth-first order, so a parent always
// has a smaller id than its children. Direct children are a singly linked
// list through FirstChild/NextSibling, which keeps drill-down O(children)
// without a separate index.
package snapshot

import (
	"bufio"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"
)

const (
	magic         = "WTCSNAP1"
	formatVersion = 2
	headerSize    = 32
	entrySize     = 56 // v2 adds CTime
	entrySizeV1   = 48
	ext           = ".wtc"
)

// Meta describes a snapshot and its scan totals.
type Meta struct {
	Format          int       `json:"format"`
	Drive           string    `json:"drive"`
	Root            string    `json:"root"`
	ScannedAt       time.Time `json:"scanned_at"`
	DurationMS      int64     `json:"duration_ms"`
	FileCount       int64     `json:"file_count"`
	DirCount        int64     `json:"dir_count"`
	TotalSize       int64     `json:"total_size"`
	ActualTotal     int64     `json:"actual_total"`
	ActualRecorded  bool      `json:"actual_recorded"`
	UnrecordedFiles int64     `json:"unrecorded_files"`
	FreeSize        int64     `json:"free_size"`
	Elevated        bool      `json:"elevated"`
}

// Entry is one file or folder. Size is the recursive total for folders.
type Entry struct {
	// Name is only used while writing; the file stores an offset into the
	// shared name table instead.
	Name        string `json:"-"`
	NameOff     uint32
	NameLen     uint16
	Flags       uint16
	Parent      uint32
	FirstChild  uint32
	NextSibling uint32
	Tag         uint32
	Size        int64
	Actual      int64 // -1 when the scan could not record it
	MTime       int64 // last modification, Unix seconds
	CTime       int64 // creation, Unix seconds
}

// Entry flag bits.
const (
	FlagDirectory = 1 << 0
	FlagReparse   = 1 << 1
)

// IsDir reports whether the entry is a directory.
func (e Entry) IsDir() bool { return e.Flags&FlagDirectory != 0 }

// IsLink reports whether the entry is a reparse point (junction or symlink).
func (e Entry) IsLink() bool { return e.Flags&FlagReparse != 0 }

// Write creates a snapshot file from entries in depth-first order.
func Write(path string, meta Meta, entries []Entry) error {
	meta.Format = formatVersion

	names := make([]byte, 0, len(entries)*16)
	for i := range entries {
		name := entries[i].Name
		if len(name) > 0xFFFF {
			name = name[:0xFFFF]
		}
		entries[i].NameOff = uint32(len(names))
		entries[i].NameLen = uint16(len(name))
		names = append(names, name...)
		// Drop the reference so the per-entry name copy can be reclaimed
		// while the file is written; the bytes now live in names.
		entries[i].Name = ""
	}
	metaBytes, err := json.Marshal(meta)
	if err != nil {
		return err
	}

	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer f.Close()

	w := bufio.NewWriterSize(f, 1<<20)
	var hdr [headerSize]byte
	copy(hdr[0:8], magic)
	binary.LittleEndian.PutUint32(hdr[8:], formatVersion)
	binary.LittleEndian.PutUint32(hdr[12:], uint32(len(entries)))
	binary.LittleEndian.PutUint32(hdr[16:], uint32(len(metaBytes)))
	binary.LittleEndian.PutUint64(hdr[20:], uint64(len(names)))
	if _, err := w.Write(hdr[:]); err != nil {
		return err
	}
	if _, err := w.Write(metaBytes); err != nil {
		return err
	}
	if pad := pad8(len(metaBytes)); pad > 0 {
		if _, err := w.Write(make([]byte, pad)); err != nil {
			return err
		}
	}

	var buf [entrySize]byte
	for i := range entries {
		e := &entries[i]
		binary.LittleEndian.PutUint32(buf[0:], e.NameOff)
		binary.LittleEndian.PutUint16(buf[4:], e.NameLen)
		binary.LittleEndian.PutUint16(buf[6:], e.Flags)
		binary.LittleEndian.PutUint32(buf[8:], e.Parent)
		binary.LittleEndian.PutUint32(buf[12:], e.FirstChild)
		binary.LittleEndian.PutUint32(buf[16:], e.NextSibling)
		binary.LittleEndian.PutUint32(buf[20:], e.Tag)
		binary.LittleEndian.PutUint64(buf[24:], uint64(e.Size))
		binary.LittleEndian.PutUint64(buf[32:], uint64(e.Actual))
		binary.LittleEndian.PutUint64(buf[40:], uint64(e.MTime))
		binary.LittleEndian.PutUint64(buf[48:], uint64(e.CTime))
		if _, err := w.Write(buf[:]); err != nil {
			return err
		}
	}
	if _, err := w.Write(names); err != nil {
		return err
	}
	if err := w.Flush(); err != nil {
		return err
	}
	return f.Sync()
}

func pad8(n int) int { return (8 - n%8) % 8 }

// ReadMeta reads only the header and metadata of a snapshot.
func ReadMeta(path string) (Meta, error) {
	f, err := os.Open(path)
	if err != nil {
		return Meta{}, err
	}
	defer f.Close()

	var hdr [headerSize]byte
	if _, err := io.ReadFull(f, hdr[:]); err != nil {
		return Meta{}, fmt.Errorf("读取快照头失败：%w", err)
	}
	if string(hdr[0:8]) != magic {
		return Meta{}, errors.New("不是 WinTreeCompare 快照文件")
	}
	if v := binary.LittleEndian.Uint32(hdr[8:]); v > formatVersion {
		return Meta{}, fmt.Errorf("快照格式版本 %d 高于程序支持的 %d", v, formatVersion)
	}
	metaLen := int(binary.LittleEndian.Uint32(hdr[16:]))
	if metaLen <= 0 || metaLen > 1<<20 {
		return Meta{}, errors.New("快照元信息损坏")
	}
	mb := make([]byte, metaLen)
	if _, err := io.ReadFull(f, mb); err != nil {
		return Meta{}, fmt.Errorf("读取快照元信息失败：%w", err)
	}
	var meta Meta
	if err := json.Unmarshal(mb, &meta); err != nil {
		return Meta{}, fmt.Errorf("解析快照元信息失败：%w", err)
	}
	return meta, nil
}

// Reader gives random access to one snapshot through a read-only mapping of
// its file. The operating system pages entries in on demand, so a large
// snapshot costs little resident memory until it is walked, and those pages
// can be reclaimed under pressure.
type Reader struct {
	data       []byte // the mapped file
	unmap      func() // releases the mapping; nil when data lives on the heap
	Meta       Meta
	count      int
	esize      int // bytes per entry (48 for v1, 56 for v2)
	entriesOff int
	namesOff   int
	closed     bool
}

// Open maps a snapshot read-only: the entry table and the shared name table
// stay in the file, and entries are decoded as they are read. Walking a
// directory tree touches only the pages it needs, and the kernel can drop
// clean mapped pages under memory pressure.
func Open(path string) (*Reader, error) {
	data, unmap, err := mapFile(path)
	if err != nil {
		return nil, err
	}
	r := &Reader{data: data, unmap: unmap}
	ok := false
	defer func() {
		if !ok {
			r.Close()
		}
	}()

	if len(data) < headerSize {
		return nil, errors.New("快照文件不完整")
	}
	if string(data[0:8]) != magic {
		return nil, errors.New("不是 WinTreeCompare 快照文件")
	}
	ver := int(binary.LittleEndian.Uint32(data[8:]))
	if ver > formatVersion {
		return nil, fmt.Errorf("快照格式版本 %d 高于程序支持的 %d", ver, formatVersion)
	}
	esize := entrySize
	if ver < 2 {
		esize = entrySizeV1
	}
	count := int(binary.LittleEndian.Uint32(data[12:]))
	metaLen := int(binary.LittleEndian.Uint32(data[16:]))
	namesLen := int64(binary.LittleEndian.Uint64(data[20:]))
	if count < 0 || count > 32<<20 || metaLen < 0 || metaLen > 1<<20 || namesLen < 0 || namesLen > 1<<31 {
		return nil, errors.New("快照头损坏")
	}
	entriesOff := int64(headerSize + metaLen + pad8(metaLen))
	namesOff := entriesOff + int64(count)*int64(esize)
	if int64(len(data)) < namesOff+namesLen {
		return nil, errors.New("快照文件不完整")
	}
	if err := json.Unmarshal(data[headerSize:headerSize+metaLen], &r.Meta); err != nil {
		return nil, fmt.Errorf("解析快照元信息失败：%w", err)
	}
	r.count = count
	r.esize = esize
	r.entriesOff = int(entriesOff)
	r.namesOff = int(namesOff)
	ok = true
	return r, nil
}

// entryBytes returns the raw bytes of a 1-based entry.
func (r *Reader) entryBytes(id uint32) []byte {
	off := r.entriesOff + int(id-1)*r.esize
	return r.data[off : off+r.esize]
}

// Close releases the snapshot mapping.
func (r *Reader) Close() error {
	if r.closed {
		return nil
	}
	r.closed = true
	if r.unmap != nil {
		r.unmap()
	}
	r.data = nil
	return nil
}

// Count is the number of entries, including the root.
func (r *Reader) Count() int { return r.count }

// Get returns the entry with a 1-based id.
func (r *Reader) Get(id uint32) (Entry, bool) {
	if id == 0 || int(id) > r.count {
		return Entry{}, false
	}
	b := r.entryBytes(id)
	e := Entry{
		NameOff:     binary.LittleEndian.Uint32(b[0:]),
		NameLen:     binary.LittleEndian.Uint16(b[4:]),
		Flags:       binary.LittleEndian.Uint16(b[6:]),
		Parent:      binary.LittleEndian.Uint32(b[8:]),
		FirstChild:  binary.LittleEndian.Uint32(b[12:]),
		NextSibling: binary.LittleEndian.Uint32(b[16:]),
		Tag:         binary.LittleEndian.Uint32(b[20:]),
		Size:        int64(binary.LittleEndian.Uint64(b[24:])),
		Actual:      int64(binary.LittleEndian.Uint64(b[32:])),
		MTime:       int64(binary.LittleEndian.Uint64(b[40:])),
	}
	if r.esize >= entrySize {
		e.CTime = int64(binary.LittleEndian.Uint64(b[48:]))
	}
	return e, true
}

// Name returns the file name of an entry.
func (r *Reader) Name(id uint32) (string, error) {
	if id == 0 || int(id) > r.count {
		return "", nil
	}
	b := r.entryBytes(id)
	off := int(binary.LittleEndian.Uint32(b[0:]))
	ln := int(binary.LittleEndian.Uint16(b[4:]))
	if ln == 0 {
		return "", nil
	}
	start := r.namesOff + off
	end := start + ln
	if start < r.namesOff || end > len(r.data) {
		return "", errors.New("快照名字表损坏")
	}
	return string(r.data[start:end]), nil
}

// Children returns the direct children of an entry in scan order.
func (r *Reader) Children(id uint32) []uint32 {
	if id == 0 || int(id) > r.count {
		return nil
	}
	b := r.entryBytes(id)
	child := binary.LittleEndian.Uint32(b[12:])
	out := make([]uint32, 0, 8)
	for child != 0 {
		out = append(out, child)
		if int(child) > r.count {
			break
		}
		cb := r.entryBytes(child)
		child = binary.LittleEndian.Uint32(cb[16:])
	}
	return out
}

// Ext returns the snapshot file extension.
func Ext() string { return ext }
