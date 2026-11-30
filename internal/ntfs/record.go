//go:build windows

package ntfs

import (
	"encoding/binary"
	"unicode/utf16"
)

const (
	attrStandardInformation = 0x10
	attrFileName            = 0x30
	attrData                = 0x80
	attrReparsePoint        = 0xC0

	recordInUse     = 0x0001
	recordDirectory = 0x0002

	fileAttrDirectory = 0x10
	fileAttrReparse   = 0x400

	nsPOSIX    = 0
	nsWin32    = 1
	nsDOS      = 2
	nsWin32DOS = 3

	nonResidentCompressed = 0x0001
	nonResidentSparse     = 0x8000

	reparseTagWOF     = 0x80000017
	reparseTagSymlink = 0xA000000C
)

// Sources of an allocation figure, ordered by trust. A compressed file's main
// stream reports its original size; the WOF side stream reports the space it
// really takes, so it must win when both are present.
const (
	srcNone = iota
	srcResident
	srcAlloc
	srcSparse
	srcCompressed
	srcWOF
)

var srcRank = [...]int{0, 1, 2, 2, 3, 4}

const filetimeEpoch = 116444736000000000 // 1601 -> 1970, in 100ns ticks

// slot is one MFT record, kept in a flat array indexed by record number.
type slot struct {
	size   int64
	actual int64 // -1 = not recorded
	mtime  int64
	ctime  int64
	tag    uint32
	base   uint32
	flags  uint8 // bit0 in use, bit1 directory, bit2 has Win32 name
	src    uint8
}

// edge is one FILE_NAME attribute: a (parent, name) pair pointing at a record.
type edge struct {
	parent    uint32
	child     uint32
	nameOff   uint32
	nameLen   uint16
	namespace uint8
	realSize  int64
}

// parser collects records, names and edges while the $MFT stream is read.
type parser struct {
	slots []slot
	pool  []byte
	edges []edge
	// linkTargets is sparse: only a few hundred records carry a reparse point.
	linkTargets map[uint32]string
	clusterSize int
	records     int
}

func newParser(count, clusterSize int) *parser {
	p := &parser{
		slots:       make([]slot, count),
		clusterSize: clusterSize,
	}
	for i := range p.slots {
		p.slots[i].actual = -1
	}
	return p
}

func (p *parser) addName(s string) (uint32, uint16) {
	off := len(p.pool)
	p.pool = append(p.pool, s...)
	n := len(s)
	if n > 0xFFFF {
		n = 0xFFFF
	}
	return uint32(off), uint16(n)
}

// parseRecord reads one FILE record that already had its USA applied.
func (p *parser) parseRecord(rec []byte, index uint32) {
	p.records++
	if index >= uint32(len(p.slots)) || len(rec) < 0x30 || string(rec[0:4]) != "FILE" {
		return
	}
	flags := binary.LittleEndian.Uint16(rec[0x16:])
	if flags&recordInUse == 0 {
		return
	}

	s := &p.slots[index]
	s.flags |= 1
	if flags&recordDirectory != 0 {
		s.flags |= 2
	}
	if len(rec) >= 0x24 {
		base := binary.LittleEndian.Uint64(rec[0x20:]) & 0x0000FFFFFFFFFFFF
		if base != uint64(index) {
			s.base = uint32(base)
		}
	}

	var (
		mtime          int64
		ctime          int64
		dataSize       int64
		hasResident    bool
		mainAlloc      int64 = -1
		mainCompressed int64 = -1
		wofAlloc       int64 = -1
		mainSparse     bool
		sparseBytes    int64
		wofSeen        bool
		tag            uint32
		linkTarget     string
	)

	off := int(binary.LittleEndian.Uint16(rec[0x14:]))
	for off+8 <= len(rec) {
		atype := binary.LittleEndian.Uint32(rec[off:])
		if atype == 0xFFFFFFFF {
			break
		}
		alen := int(binary.LittleEndian.Uint32(rec[off+4:]))
		if alen < 8 || off+alen > len(rec) {
			break
		}
		nonResident := rec[off+8] != 0
		nameLen := int(rec[off+9])

		switch atype {
		case attrStandardInformation:
			if !nonResident {
				vsize := int(binary.LittleEndian.Uint32(rec[off+0x10:]))
				voff := int(binary.LittleEndian.Uint16(rec[off+0x14:]))
				if voff > 0 && off+voff+vsize <= len(rec) {
					base := off + voff
					if vsize >= 0x08 {
						ctime = filetimeToUnix(int64(binary.LittleEndian.Uint64(rec[base:])))
					}
					if vsize >= 0x18 {
						mtime = filetimeToUnix(int64(binary.LittleEndian.Uint64(rec[base+0x10:])))
					}
					if vsize >= 0x28 {
						fa := binary.LittleEndian.Uint32(rec[base+0x20:])
						if fa&fileAttrDirectory != 0 {
							s.flags |= 2
						}
					}
				}
			}

		case attrFileName:
			if !nonResident {
				vsize := int(binary.LittleEndian.Uint32(rec[off+0x10:]))
				voff := int(binary.LittleEndian.Uint16(rec[off+0x14:]))
				if voff > 0 && off+voff+vsize <= len(rec) {
					if name, parent, realSize, ns, fa, ok := parseFileName(rec[off+voff : off+voff+vsize]); ok {
						child := edgeChild(index, s.base)
						nameOff, nameLen := p.addName(name)
						p.edges = append(p.edges, edge{
							parent:    parent,
							child:     child,
							nameOff:   nameOff,
							nameLen:   nameLen,
							namespace: ns,
							realSize:  realSize,
						})
						if int(child) < len(p.slots) {
							if ns == nsWin32 || ns == nsWin32DOS || ns == nsPOSIX {
								p.slots[child].flags |= 4
							}
							if fa&fileAttrDirectory != 0 {
								p.slots[child].flags |= 2
							}
						}
					}
				}
			}

		case attrData:
			if nameLen == 0 {
				if !nonResident {
					vsize := int(binary.LittleEndian.Uint32(rec[off+0x10:]))
					if int64(vsize) > dataSize {
						dataSize = int64(vsize)
					}
					hasResident = true
					break
				}
				if alen < 0x40 || off+0x40 > len(rec) {
					break
				}
				if rs := int64(binary.LittleEndian.Uint64(rec[off+0x30:])); rs > dataSize {
					dataSize = rs
				}
				vcn := int64(binary.LittleEndian.Uint64(rec[off+0x10:]))
				shape := binary.LittleEndian.Uint32(rec[off+0x0C:])
				if mainAlloc < 0 && vcn == 0 {
					if a := int64(binary.LittleEndian.Uint64(rec[off+0x28:])); a >= 0 {
						mainAlloc = a
					}
				}
				if shape&nonResidentSparse != 0 {
					mainSparse = true
					if ro := int(binary.LittleEndian.Uint16(rec[off+0x20:])); ro > 0 && off+ro < len(rec) {
						sparseBytes += runBytes(rec[off+ro:off+alen]) * int64(p.clusterSize)
					}
				}
				if shape&nonResidentCompressed != 0 && vcn == 0 && alen >= 0x48 && off+0x48 <= len(rec) {
					if c := int64(binary.LittleEndian.Uint64(rec[off+0x40:])); c >= 0 {
						mainCompressed = c
					}
				}
			} else if nameLen == 17 {
				// "WofCompressedData": the side stream of an NTFS-compressed file.
				if no := int(binary.LittleEndian.Uint16(rec[off+0x0A:])); no > 0 && off+no+34 <= len(rec) &&
					string(utf16Bytes(rec[off+no:off+no+34])) == "WofCompressedData" {
					wofSeen = true
					if !nonResident {
						wofAlloc = 0
					} else if alen >= 0x30 && off+0x30 <= len(rec) &&
						binary.LittleEndian.Uint64(rec[off+0x10:]) == 0 {
						if a := int64(binary.LittleEndian.Uint64(rec[off+0x28:])); a >= 0 {
							wofAlloc = a
						}
					}
				}
			}

		case attrReparsePoint:
			if !nonResident {
				vsize := int(binary.LittleEndian.Uint32(rec[off+0x10:]))
				voff := int(binary.LittleEndian.Uint16(rec[off+0x14:]))
				if voff > 0 && vsize >= 4 && off+voff+4 <= len(rec) {
					tag = binary.LittleEndian.Uint32(rec[off+voff:])
				}
				if voff > 0 && vsize >= 16 && off+voff+vsize <= len(rec) {
					linkTarget = parseReparseTarget(rec[off+voff:off+voff+vsize], tag)
				}
			}
		}
		off += alen
	}

	s.mtime = mtime
	s.ctime = ctime
	if dataSize > s.size {
		s.size = dataSize
	}
	s.tag = tag
	if linkTarget != "" {
		if p.linkTargets == nil {
			p.linkTargets = make(map[uint32]string)
		}
		p.linkTargets[index] = linkTarget
	}

	if s.flags&2 != 0 {
		return // directory: no allocation to record
	}
	switch {
	case wofSeen || tag == reparseTagWOF:
		if wofAlloc >= 0 {
			s.actual, s.src = wofAlloc, srcWOF
		}
	case mainCompressed >= 0:
		s.actual, s.src = mainCompressed, srcCompressed
	case mainSparse:
		s.actual, s.src = sparseBytes, srcSparse
	case mainAlloc >= 0:
		s.actual, s.src = mainAlloc, srcAlloc
	case hasResident:
		s.actual, s.src = 0, srcResident
	}
}

func parseFileName(content []byte) (name string, parent uint32, realSize int64, namespace uint8, attrs uint32, ok bool) {
	if len(content) < 0x42 {
		return "", 0, 0, 0, 0, false
	}
	parentRef := binary.LittleEndian.Uint64(content[0:]) & 0x0000FFFFFFFFFFFF
	realSize = int64(binary.LittleEndian.Uint64(content[0x30:]))
	attrs = binary.LittleEndian.Uint32(content[0x38:])
	nameLen := int(content[0x40])
	namespace = content[0x41]
	if nameLen == 0 || 0x42+nameLen*2 > len(content) {
		return "", 0, 0, 0, 0, false
	}
	if realSize < 0 {
		realSize = 0
	}
	return utf16Bytes(content[0x42 : 0x42+nameLen*2]), uint32(parentRef), realSize, namespace, attrs, true
}

func edgeChild(index, base uint32) uint32 {
	if base != 0 {
		return base
	}
	return index
}

func utf16Bytes(b []byte) string {
	n := len(b) / 2
	u := make([]uint16, n)
	for i := 0; i < n; i++ {
		u[i] = binary.LittleEndian.Uint16(b[i*2:])
	}
	return string(utf16.Decode(u))
}

func filetimeToUnix(ft int64) int64 {
	if ft <= 0 {
		return 0
	}
	v := (ft - filetimeEpoch) / 10_000_000
	if v < 0 {
		return 0
	}
	return v
}

// runBytes counts clusters that are actually allocated: a run with no offset
// is a hole and costs nothing on disk.
func runBytes(runlist []byte) int64 {
	var clusters int64
	for i := 0; i < len(runlist); {
		head := runlist[i]
		i++
		if head == 0 {
			break
		}
		lenSize := int(head & 0x0F)
		offSize := int(head >> 4)
		if lenSize == 0 || i+lenSize+offSize > len(runlist) {
			break
		}
		n := readUintLE(runlist[i : i+lenSize])
		i += lenSize + offSize
		if offSize != 0 {
			clusters += n
		}
	}
	return clusters
}

func parseReparseTarget(buf []byte, tag uint32) string {
	if len(buf) < 16 {
		return ""
	}
	pathOff := 16
	if tag == reparseTagSymlink {
		pathOff = 20
	}
	subOff := int(binary.LittleEndian.Uint16(buf[8:]))
	subLen := int(binary.LittleEndian.Uint16(buf[10:]))
	printOff := int(binary.LittleEndian.Uint16(buf[12:]))
	printLen := int(binary.LittleEndian.Uint16(buf[14:]))
	for _, cand := range [][2]int{{printOff, printLen}, {subOff, subLen}} {
		off, n := cand[0], cand[1]
		if n <= 0 {
			continue
		}
		start := pathOff + off
		end := start + n
		if start < pathOff || end > len(buf) {
			continue
		}
		if text := cleanLinkTarget(utf16Bytes(buf[start:end])); text != "" {
			return text
		}
	}
	return ""
}

func cleanLinkTarget(s string) string {
	for _, prefix := range []string{`\??\UNC\`, `\\?\UNC\`} {
		if len(s) >= len(prefix) && s[:len(prefix)] == prefix {
			return `\\` + s[len(prefix):]
		}
	}
	for _, prefix := range []string{`\??\`, `\\?\`} {
		if len(s) >= len(prefix) && s[:len(prefix)] == prefix {
			return s[len(prefix):]
		}
	}
	return s
}
