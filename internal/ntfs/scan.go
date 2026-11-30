//go:build windows

package ntfs

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"wintreecompare/internal/snapshot"
)

// ErrCanceled is returned when the caller stops a scan.
var ErrCanceled = errors.New("扫描已取消")

// Progress is one step of a scan, suitable for a progress bar.
type Progress struct {
	Phase   string `json:"phase"`
	Message string `json:"message"`
	Done    int64  `json:"done"`
	Total   int64  `json:"total"`
	Percent int    `json:"percent"`
}

// Options controls a scan.
type Options struct {
	Progress func(Progress)
	Canceled func() bool
}

const (
	readChunk  = 4 << 20
	sizeLimit  = 1 << 62
	maxRecords = 32 << 20
	rootRecord = 5
)

// Scan reads the whole $MFT of a volume and writes a snapshot to dest.
func Scan(drive, dest string, opts Options) (snapshot.Meta, error) {
	vol, err := OpenVolume(drive)
	if err != nil {
		return snapshot.Meta{}, err
	}
	defer vol.Close()
	return scanVolumeAt(vol, drive, drive+`:\`, dest, FreeBytes(drive+`:\`), IsElevated(), opts)
}

// ScanDir reads the $MFT of the volume holding dir and writes a snapshot of
// dir's subtree to dest. The snapshot's root is dir, so later comparisons and
// browsing work relative to it.
func ScanDir(dir, dest string, opts Options) (snapshot.Meta, error) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return snapshot.Meta{}, err
	}
	abs = filepath.Clean(abs)
	st, err := os.Stat(abs)
	if err != nil {
		return snapshot.Meta{}, fmt.Errorf("打开目录失败：%w", err)
	}
	if !st.IsDir() {
		return snapshot.Meta{}, fmt.Errorf("不是目录：%s", abs)
	}
	volName := filepath.VolumeName(abs)
	if volName == "" {
		return snapshot.Meta{}, fmt.Errorf("不从属于本地卷：%s", abs)
	}
	drive := strings.ToUpper(strings.TrimSuffix(volName, ":"))
	vol, err := OpenVolume(drive)
	if err != nil {
		return snapshot.Meta{}, err
	}
	defer vol.Close()
	return scanVolumeAt(vol, drive, abs, dest, FreeBytes(volName+`\`), IsElevated(), opts)
}

// scanVolume is the whole-volume form of scanVolumeAt, kept for tests.
func scanVolume(vol io.ReaderAt, drive, dest string, freeSize int64, elevated bool, opts Options) (snapshot.Meta, error) {
	return scanVolumeAt(vol, drive, drive+`:\`, dest, freeSize, elevated, opts)
}

// scanVolumeAt is the reader-agnostic part of Scan, so a test can feed it an
// image of a volume instead of a drive. rootPath limits the snapshot to that
// directory's subtree.
func scanVolumeAt(vol io.ReaderAt, drive, rootPath, dest string, freeSize int64, elevated bool, opts Options) (snapshot.Meta, error) {
	start := time.Now()
	meta := snapshot.Meta{
		Drive:     drive,
		Root:      filepath.Clean(rootPath),
		ScannedAt: start.UTC(),
		Elevated:  elevated,
	}
	report := func(phase, message string, done, total int64) {
		if opts.Progress == nil {
			return
		}
		pct := 0
		if total > 0 {
			pct = int(done * 100 / total)
			if pct > 100 {
				pct = 100
			}
		}
		opts.Progress(Progress{Phase: phase, Message: message, Done: done, Total: total, Percent: pct})
	}
	canceled := func() bool { return opts.Canceled != nil && opts.Canceled() }

	report("open", "读取卷信息", 0, 0)
	bootRaw := make([]byte, 512)
	if _, err := vol.ReadAt(bootRaw, 0); err != nil {
		return meta, fmt.Errorf("读取引导扇区失败：%w", err)
	}
	boot, err := ParseBoot(bootRaw)
	if err != nil {
		return meta, err
	}

	// $MFT record 0 carries the runlist of the whole table.
	first := make([]byte, boot.RecordSize)
	if _, err := vol.ReadAt(first, boot.MFTLCN*int64(boot.ClusterSize)); err != nil {
		return meta, fmt.Errorf("读取 $MFT 首记录失败：%w", err)
	}
	if string(first[0:4]) != "FILE" {
		return meta, errors.New("$MFT 首记录损坏")
	}
	applyUSA(first, boot.BytesPerSector)
	if hasAttributeList(first) {
		return meta, errors.New("该卷的 $MFT 使用属性列表，暂不支持")
	}
	runlist := findDataRunlist(first)
	if len(runlist) == 0 {
		return meta, errors.New("未找到 $MFT 的数据运行表")
	}
	runs := DecodeRunlist(runlist, boot.ClusterSize)
	var totalBytes int64
	for _, r := range runs {
		if r.Length > 0 {
			totalBytes += r.Length
		}
	}
	count := int(totalBytes / int64(boot.RecordSize))
	if count <= 0 {
		return meta, errors.New("$MFT 为空")
	}
	if count > maxRecords {
		return meta, fmt.Errorf("$MFT 记录数异常：%d", count)
	}

	if canceled() {
		return meta, ErrCanceled
	}

	p := newParser(count, boot.ClusterSize)
	report("mft", "读取并解析 $MFT", 0, totalBytes)
	if err := readRecords(vol, boot, runs, count, p, totalBytes, func(done int64) {
		report("mft", "读取并解析 $MFT", done, totalBytes)
	}, canceled); err != nil {
		return meta, err
	}

	p.mergeExtensions()

	if count <= rootRecord || p.slots[rootRecord].flags&1 == 0 {
		return meta, errors.New("$MFT 缺少根目录记录")
	}

	if canceled() {
		return meta, ErrCanceled
	}
	report("tree", "构建目录树", int64(p.records), int64(p.records))
	rootRec, err := findDirectoryRecord(p, meta.Root)
	if err != nil {
		return meta, err
	}
	wholeVolume := strings.EqualFold(filepath.Clean(meta.Root), filepath.Clean(drive+`:\`))
	entries, files, dirs, unrecorded := buildEntries(p, rootRec, wholeVolume)
	// The parser's record, edge and name arrays are no longer needed; drop
	// the reference so they can be reclaimed before the snapshot is written.
	p = nil
	if len(entries) == 0 {
		return meta, errors.New("未能从 $MFT 构建目录树")
	}

	if canceled() {
		return meta, ErrCanceled
	}

	meta.FileCount = files
	meta.DirCount = dirs
	meta.TotalSize = entries[0].Size
	if entries[0].Actual >= 0 {
		meta.ActualTotal = entries[0].Actual
	}
	meta.UnrecordedFiles = unrecorded
	meta.ActualRecorded = files == 0 || unrecorded < files
	meta.FreeSize = freeSize
	meta.DurationMS = time.Since(start).Milliseconds()
	meta.ScannedAt = start.UTC()

	report("write", "写入快照", 0, 0)
	tmp := dest + ".tmp"
	if err := snapshot.Write(tmp, meta, entries); err != nil {
		os.Remove(tmp)
		return meta, err
	}
	if err := os.Rename(tmp, dest); err != nil {
		os.Remove(tmp)
		return meta, fmt.Errorf("保存快照失败：%w", err)
	}
	report("done", "扫描完成", 1, 1)
	return meta, nil
}

func readRecords(
	vol io.ReaderAt,
	boot BootInfo,
	runs []Run,
	count int,
	p *parser,
	totalBytes int64,
	progress func(done int64),
	canceled func() bool,
) error {
	buf := make([]byte, readChunk+boot.RecordSize)
	carry := 0
	index := 0
	var done int64
	for _, run := range runs {
		if run.Length <= 0 {
			continue
		}
		var diskOff int64
		if run.LCN >= 0 {
			diskOff = run.LCN * int64(boot.ClusterSize)
		}
		remaining := run.Length
		for remaining > 0 {
			if canceled() {
				return ErrCanceled
			}
			n := int64(readChunk)
			if n > remaining {
				n = remaining
			}
			chunk := buf[carry : carry+int(n)]
			if run.LCN >= 0 {
				if _, err := vol.ReadAt(chunk, diskOff); err != nil {
					if err == io.EOF {
						return fmt.Errorf("$MFT 读取提前结束")
					}
					return fmt.Errorf("读取 $MFT 失败：%w", err)
				}
			} else {
				clear(chunk)
			}
			diskOff += n
			remaining -= n

			total := carry + int(n)
			full := total / boot.RecordSize * boot.RecordSize
			for i := 0; i < full; i += boot.RecordSize {
				rec := buf[i : i+boot.RecordSize]
				if string(rec[0:4]) == "FILE" {
					applyUSA(rec, boot.BytesPerSector)
				}
				if index < count {
					p.parseRecord(rec, uint32(index))
				}
				index++
			}
			carry = total - full
			copy(buf[:carry], buf[full:total])

			done += n
			if progress != nil {
				progress(done)
			}
		}
	}
	return nil
}

func (p *parser) mergeExtensions() {
	n := len(p.slots)
	for i := 0; i < n; i++ {
		s := &p.slots[i]
		if s.flags&1 == 0 || s.base == 0 || int(s.base) == i {
			continue
		}
		base := int(s.base)
		if base >= n || p.slots[base].flags&1 == 0 {
			continue
		}
		b := &p.slots[base]
		if s.size > b.size {
			b.size = s.size
		}
		if s.flags&2 != 0 {
			b.flags |= 2
		}
		if s.actual >= 0 {
			switch {
			case b.actual < 0:
				b.actual, b.src = s.actual, s.src
			case s.src == srcSparse && b.src == srcSparse:
				b.actual = clamp(b.actual + s.actual)
			case srcRank[s.src] > srcRank[b.src]:
				b.actual, b.src = s.actual, s.src
			}
		}
		if s.mtime != 0 && b.mtime == 0 {
			b.mtime = s.mtime
		}
		if s.ctime != 0 && b.ctime == 0 {
			b.ctime = s.ctime
		}
		if s.tag != 0 && b.tag == 0 {
			b.tag = s.tag
		}
		if p.linkTargets != nil {
			if target, ok := p.linkTargets[uint32(i)]; ok {
				if _, exists := p.linkTargets[uint32(base)]; !exists {
					p.linkTargets[uint32(base)] = target
				}
			}
		}
	}
}

// buildEntries runs a depth-first walk from the root record, assigning the
// compact snapshot ids and linking direct children.
// findDirectoryRecord resolves an absolute directory path to the MFT record
// that holds it, walking the volume's own names from the root record.
func findDirectoryRecord(p *parser, root string) (uint32, error) {
	clean := filepath.Clean(root)
	vol := filepath.VolumeName(clean)
	rel := strings.Trim(strings.TrimPrefix(clean, vol), `\`)
	if rel == "" {
		return rootRecord, nil
	}
	cur := uint32(rootRecord)
	for _, part := range strings.Split(rel, `\`) {
		if part == "" {
			continue
		}
		next := findChildDirectory(p, cur, part)
		if next == 0 {
			return 0, fmt.Errorf("目录不在该卷的 MFT 中：%s", clean)
		}
		cur = next
	}
	return cur, nil
}

func findChildDirectory(p *parser, parent uint32, name string) uint32 {
	for i := range p.edges {
		e := &p.edges[i]
		if e.parent != parent || int(e.child) >= len(p.slots) {
			continue
		}
		s := &p.slots[e.child]
		if s.flags&1 == 0 || s.base != 0 || s.flags&2 == 0 {
			continue
		}
		if int(e.nameOff)+int(e.nameLen) > len(p.pool) {
			continue
		}
		n := p.pool[int(e.nameOff) : int(e.nameOff)+int(e.nameLen)]
		if strings.EqualFold(string(n), name) {
			return e.child
		}
	}
	return 0
}

func buildEntries(p *parser, rootRec uint32, wholeVolume bool) ([]snapshot.Entry, int64, int64, int64) {
	n := len(p.slots)
	live := func(rec uint32) bool {
		return int(rec) < n && p.slots[rec].flags&1 != 0 && p.slots[rec].base == 0
	}

	// Reject DOS-only aliases when the record also has a Win32 name, and drop
	// edges whose target is not a live base record.
	accepted := make([]uint32, 0, len(p.edges))
	counts := make([]int32, n+1)
	for i := range p.edges {
		e := &p.edges[i]
		if !live(e.child) || int(e.parent) >= n || e.parent == e.child {
			continue
		}
		target := p.slots[e.child]
		if target.flags&4 != 0 && e.namespace == nsDOS {
			continue
		}
		accepted = append(accepted, uint32(i))
		counts[e.parent]++
	}

	first := make([]uint32, n+1)
	var running uint32
	for i := 0; i <= n; i++ {
		first[i] = running
		running += uint32(counts[i])
	}
	cursor := make([]uint32, n+1)
	copy(cursor, first)
	order := make([]uint32, len(accepted))
	for _, ei := range accepted {
		parent := p.edges[ei].parent
		order[cursor[parent]] = ei
		cursor[parent]++
	}

	// Whole-volume scans produce nearly one entry per live record. Sizing the
	// slice up front avoids the reallocation copies that would briefly hold
	// two large backing arrays while the parser tables are still alive.
	capacity := 1024
	if wholeVolume {
		liveBase := 0
		for i := range p.slots {
			s := &p.slots[i]
			if s.flags&1 != 0 && s.base == 0 {
				liveBase++
			}
		}
		if liveBase+1 > capacity {
			capacity = liveBase + 1
		}
	}
	entries := make([]snapshot.Entry, 0, capacity)
	root := p.slots[rootRec]
	entries = append(entries, snapshot.Entry{
		Name:   "",
		Flags:  snapshot.FlagDirectory,
		Size:   0,
		Actual: -1,
		MTime:  root.mtime,
		CTime:  root.ctime,
		Tag:    root.tag,
	})

	expanded := make([]bool, n)
	expanded[rootRec] = true
	type frame struct {
		rec       uint32
		pos, end  uint32
		id        uint32
		lastChild uint32
	}
	stack := []frame{{
		rec: rootRec,
		pos: first[rootRec],
		end: first[rootRec+1],
		id:  1,
	}}

	for len(stack) > 0 {
		f := &stack[len(stack)-1]
		if f.pos >= f.end {
			stack = stack[:len(stack)-1]
			continue
		}
		e := &p.edges[order[f.pos]]
		f.pos++
		child := e.child
		if expanded[child] || !live(child) {
			continue
		}
		expanded[child] = true

		s := &p.slots[child]
		name := ""
		if int(e.nameOff)+int(e.nameLen) <= len(p.pool) {
			name = string(p.pool[e.nameOff : int(e.nameOff)+int(e.nameLen)])
		}
		isDir := s.flags&2 != 0
		size := s.size
		if !isDir && size < e.realSize {
			size = e.realSize
		}
		size = clamp(size)
		id := uint32(len(entries) + 1)
		entry := snapshot.Entry{
			Name:   name,
			Parent: f.id,
			MTime:  s.mtime,
			CTime:  s.ctime,
			Tag:    s.tag,
			Size:   size,
			Actual: -1,
		}
		if isDir {
			entry.Flags |= snapshot.FlagDirectory
			entry.Size = 0
		} else if s.actual >= 0 {
			entry.Actual = clamp(s.actual)
		}
		if s.tag != 0 {
			entry.Flags |= snapshot.FlagReparse
		}
		entries = append(entries, entry)

		if f.lastChild != 0 {
			entries[f.lastChild-1].NextSibling = id
		} else {
			entries[f.id-1].FirstChild = id
		}
		f.lastChild = id

		if isDir {
			stack = append(stack, frame{
				rec: child,
				pos: first[child],
				end: first[child+1],
				id:  id,
			})
		}
	}

	var files, dirs, unrecorded int64
	dirs = 1 // the root
	for i := 1; i < len(entries); i++ {
		if entries[i].IsDir() {
			dirs++
		} else {
			files++
			if entries[i].Actual < 0 {
				unrecorded++
			}
		}
	}

	for i := len(entries) - 1; i >= 1; i-- {
		e := &entries[i]
		parent := int(e.Parent)
		if parent <= 0 || parent > i {
			continue
		}
		pe := &entries[parent-1]
		pe.Size = clamp(pe.Size + e.Size)
		if e.Actual >= 0 {
			if pe.Actual < 0 {
				pe.Actual = e.Actual
			} else {
				pe.Actual = clamp(pe.Actual + e.Actual)
			}
		}
	}

	return entries, files, dirs, unrecorded
}

func clamp(v int64) int64 {
	if v < 0 {
		return 0
	}
	if v > sizeLimit {
		return sizeLimit
	}
	return v
}

func hasAttributeList(rec []byte) bool {
	return containsAttribute(rec, 0x20)
}

func containsAttribute(rec []byte, want uint32) bool {
	found := false
	forEachAttribute(rec, func(atype uint32, _ int, _ bool) bool {
		if atype == want {
			found = true
			return false
		}
		return true
	})
	return found
}

func findDataRunlist(rec []byte) []byte {
	var out []byte
	forEachAttribute(rec, func(atype uint32, off int, nonResident bool) bool {
		if atype != attrData || !nonResident {
			return true
		}
		if alen := int(binary.LittleEndian.Uint32(rec[off+4:])); alen < 10 || rec[off+9] != 0 { // named stream
			return true
		}
		alen := int(binary.LittleEndian.Uint32(rec[off+4:]))
		runOff := int(binary.LittleEndian.Uint16(rec[off+0x20:]))
		if runOff > 0 && off+runOff < off+alen {
			out = rec[off+runOff : off+alen]
			return false
		}
		return true
	})
	return out
}

func forEachAttribute(rec []byte, fn func(atype uint32, off int, nonResident bool) bool) {
	if len(rec) < 0x18 {
		return
	}
	off := int(binary.LittleEndian.Uint16(rec[0x14:]))
	for off+8 <= len(rec) {
		atype := binary.LittleEndian.Uint32(rec[off:])
		if atype == 0xFFFFFFFF {
			return
		}
		alen := int(binary.LittleEndian.Uint32(rec[off+4:]))
		if alen < 8 || off+alen > len(rec) {
			return
		}
		if !fn(atype, off, rec[off+8] != 0) {
			return
		}
		off += alen
	}
}
