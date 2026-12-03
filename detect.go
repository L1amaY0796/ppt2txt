package main

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"unicode/utf16"
)

// Exit codes, as defined in ppt2txt.md.
const (
	exitOK        = 0
	exitGeneral   = 1
	exitFormat    = 2
	exitEncrypted = 3
)

// codedError is an error that determines the process exit code.
type codedError struct {
	code int
	msg  string
}

func (e *codedError) Error() string { return e.msg }

func formatError(msg string) error { return &codedError{exitFormat, msg} }

func exitCode(err error) int {
	var ce *codedError
	if errors.As(err, &ce) {
		return ce.code
	}
	return exitGeneral
}

var (
	zipMagic = []byte{0x50, 0x4B, 0x03, 0x04}
	oleMagic = []byte{0xD0, 0xCF, 0x11, 0xE0, 0xA1, 0xB1, 0x1A, 0xE1}
)

// checkContainer returns nil when the file is a ZIP, and otherwise an error
// saying why the file cannot be read.
func checkContainer(r io.ReaderAt, size int64) error {
	head := make([]byte, 8)
	n, err := r.ReadAt(head, 0)
	if err != nil && err != io.EOF {
		return err
	}
	head = head[:n]
	switch {
	case bytes.HasPrefix(head, zipMagic):
		return nil
	case bytes.Equal(head, oleMagic):
		return classifyOLE(r, size)
	}
	return formatError("不支援的檔案格式")
}

func classifyOLE(r io.ReaderAt, size int64) error {
	names, err := oleEntryNames(r, size)
	if err != nil {
		return formatError("OLE2 容器損毀：" + err.Error())
	}
	switch {
	case names["EncryptedPackage"] && names["EncryptionInfo"]:
		return &codedError{exitEncrypted, "檔案受密碼加密保護"}
	case names["PowerPoint Document"]:
		return formatError("v1 尚不支援舊版 .ppt 格式")
	}
	return formatError("不支援的 OLE2 檔案")
}

const (
	oleHeaderSize  = 512
	oleHeaderDIFAT = 109
	oleMaxSector   = 0xFFFFFFFA // larger values are markers, not sectors
)

// oleEntryNames lists the directory entries of an OLE2 compound file.
func oleEntryNames(r io.ReaderAt, size int64) (map[string]bool, error) {
	le := binary.LittleEndian
	header := make([]byte, oleHeaderSize)
	if _, err := r.ReadAt(header, 0); err != nil {
		return nil, errors.New("標頭不完整")
	}
	shift := le.Uint16(header[30:])
	if shift != 9 && shift != 12 {
		return nil, errors.New("sector 大小無效")
	}
	sectorSize := int64(1) << shift
	maxSectors := size/sectorSize + 1
	perSector := uint32(sectorSize / 4)

	readSector := func(n uint32) ([]byte, error) {
		buf := make([]byte, sectorSize)
		got, err := r.ReadAt(buf, (int64(n)+1)*sectorSize)
		if got == 0 && err != nil {
			return nil, errors.New("sector 超出檔案範圍")
		}
		return buf, nil // a short final sector is tolerated
	}

	// The DIFAT lists the sectors that hold the FAT.
	var fat []uint32
	for i := 0; i < oleHeaderDIFAT; i++ {
		fat = append(fat, le.Uint32(header[76+4*i:]))
	}
	next := le.Uint32(header[68:])
	for i := int64(0); next < oleMaxSector; i++ {
		if i > maxSectors {
			return nil, errors.New("DIFAT 循環")
		}
		buf, err := readSector(next)
		if err != nil {
			return nil, err
		}
		for j := uint32(0); j < perSector-1; j++ {
			fat = append(fat, le.Uint32(buf[4*j:]))
		}
		next = le.Uint32(buf[4*(perSector-1):])
	}

	names := map[string]bool{}
	sector := le.Uint32(header[48:])
	for i := int64(0); sector < oleMaxSector; i++ {
		if i > maxSectors {
			return nil, errors.New("目錄循環")
		}
		buf, err := readSector(sector)
		if err != nil {
			return nil, err
		}
		for off := 0; off+128 <= len(buf); off += 128 {
			entry := buf[off : off+128]
			nameLen := int(le.Uint16(entry[64:])) // bytes, including the NUL
			if entry[66] == 0 || nameLen < 2 || nameLen > 64 {
				continue
			}
			units := make([]uint16, nameLen/2-1)
			for k := range units {
				units[k] = le.Uint16(entry[2*k:])
			}
			names[string(utf16.Decode(units))] = true
		}
		idx := sector / perSector
		if int64(idx) >= int64(len(fat)) || fat[idx] >= oleMaxSector {
			return nil, errors.New("FAT 不完整")
		}
		buf, err = readSector(fat[idx])
		if err != nil {
			return nil, err
		}
		sector = le.Uint32(buf[4*(sector%perSector):])
	}
	return names, nil
}
