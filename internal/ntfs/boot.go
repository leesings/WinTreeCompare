//go:build windows

package ntfs

import (
	"encoding/binary"
	"errors"
	"fmt"
)

// BootInfo is what the NTFS boot sector says about the layout we need.
type BootInfo struct {
	BytesPerSector    int
	SectorsPerCluster int
	ClusterSize       int
	MFTLCN            int64
	RecordSize        int
}

// ParseBoot reads the BIOS parameter block of an NTFS volume.
func ParseBoot(boot []byte) (BootInfo, error) {
	if len(boot) < 0x50 {
		return BootInfo{}, errors.New("引导扇区过短")
	}
	if string(boot[3:11]) != "NTFS    " {
		return BootInfo{}, errors.New("不是 NTFS 卷")
	}
	bps := int(binary.LittleEndian.Uint16(boot[0x0B:]))
	spc := int(boot[0x0D])
	if bps == 0 || spc == 0 {
		return BootInfo{}, errors.New("引导扇区参数无效")
	}
	mftLCN := int64(binary.LittleEndian.Uint64(boot[0x30:]))
	rawCPS := int8(boot[0x40])
	var recordSize int
	if rawCPS < 0 {
		recordSize = 1 << (-rawCPS)
	} else {
		recordSize = int(rawCPS) * spc * bps
	}
	if recordSize < 512 || recordSize > 65536 {
		return BootInfo{}, fmt.Errorf("文件记录大小异常：%d", recordSize)
	}
	return BootInfo{
		BytesPerSector:    bps,
		SectorsPerCluster: spc,
		ClusterSize:       bps * spc,
		MFTLCN:            mftLCN,
		RecordSize:        recordSize,
	}, nil
}

// Run is a contiguous extent of the $MFT data stream. LCN < 0 marks a hole.
type Run struct {
	LCN    int64
	Length int64
}

// DecodeRunlist turns a non-resident attribute runlist into extents.
func DecodeRunlist(data []byte, clusterSize int) []Run {
	runs := make([]Run, 0, 16)
	prevLCN := int64(0)
	for i := 0; i < len(data); {
		header := data[i]
		i++
		if header == 0 {
			break
		}
		lenSize := int(header & 0x0F)
		offSize := int(header >> 4)
		if lenSize == 0 || i+lenSize+offSize > len(data) {
			break
		}
		runLen := readUintLE(data[i : i+lenSize])
		i += lenSize
		if offSize == 0 {
			runs = append(runs, Run{LCN: -1, Length: runLen * int64(clusterSize)})
			continue
		}
		delta := readIntLE(data[i : i+offSize])
		i += offSize
		prevLCN += delta
		runs = append(runs, Run{LCN: prevLCN, Length: runLen * int64(clusterSize)})
	}
	return runs
}

func readUintLE(b []byte) int64 {
	var v uint64
	for i := len(b) - 1; i >= 0; i-- {
		v = v<<8 | uint64(b[i])
	}
	return int64(v)
}

func readIntLE(b []byte) int64 {
	v := readUintLE(b)
	if len(b) > 0 && b[len(b)-1]&0x80 != 0 {
		v |= ^int64(0) << (uint(len(b)) * 8)
	}
	return v
}

// applyUSA repairs a FILE record with its Update Sequence Array. NTFS stores
// the last two bytes of every sector in the array, replacing them with a
// sequence number; without the fixup those bytes are not the real content.
func applyUSA(record []byte, bytesPerSector int) {
	if len(record) < 8 || bytesPerSector <= 0 {
		return
	}
	usaOff := int(binary.LittleEndian.Uint16(record[0x04:]))
	usaCount := int(binary.LittleEndian.Uint16(record[0x06:]))
	if usaOff == 0 || usaCount < 2 || usaOff+usaCount*2 > len(record) {
		return
	}
	for s := 0; s < usaCount-1; s++ {
		sectorEnd := (s + 1) * bytesPerSector
		if sectorEnd > len(record) {
			break
		}
		src := usaOff + 2 + s*2
		dst := sectorEnd - 2
		record[dst] = record[src]
		record[dst+1] = record[src+1]
	}
}
