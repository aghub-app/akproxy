package cli

import (
	"encoding/binary"
	"fmt"
	"strings"
	"unicode/utf16"
)

const (
	ioReparseTagMountPoint     = 0xA0000003
	maxReparseDataBufferLength = 16 * 1024
)

// encodeMountPointReparseBuffer builds a Win32 REPARSE_DATA_BUFFER for an NTFS
// directory junction (IO_REPARSE_TAG_MOUNT_POINT). Using LittleEndian encoding
// avoids Go struct-padding pitfalls and allows byte-exact tests on every OS.
func encodeMountPointReparseBuffer(absTarget string) ([]byte, error) {
	printName := strings.TrimPrefix(absTarget, `\\?\`)
	var subName string
	if strings.HasPrefix(printName, `\\`) {
		subName = `\??\UNC\` + strings.TrimPrefix(printName, `\\`)
	} else {
		subName = `\??\` + printName
	}

	subUnits := utf16.Encode([]rune(subName))
	printUnits := utf16.Encode([]rune(printName))
	subBytes := len(subUnits) * 2
	printBytes := len(printUnits) * 2
	pathBytes := (len(subUnits) + 1 + len(printUnits) + 1) * 2
	total := 16 + pathBytes
	if total > maxReparseDataBufferLength {
		return nil, fmt.Errorf("junction target path too long: %d bytes", total)
	}

	buf := make([]byte, total)
	binary.LittleEndian.PutUint32(buf[0:4], ioReparseTagMountPoint)
	binary.LittleEndian.PutUint16(buf[4:6], uint16(8+pathBytes))
	binary.LittleEndian.PutUint16(buf[6:8], 0)
	binary.LittleEndian.PutUint16(buf[8:10], 0)
	binary.LittleEndian.PutUint16(buf[10:12], uint16(subBytes))
	binary.LittleEndian.PutUint16(buf[12:14], uint16(subBytes+2))
	binary.LittleEndian.PutUint16(buf[14:16], uint16(printBytes))

	offset := 16
	for _, u := range subUnits {
		binary.LittleEndian.PutUint16(buf[offset:offset+2], u)
		offset += 2
	}
	offset += 2 // NUL terminator for SubstituteName
	for _, u := range printUnits {
		binary.LittleEndian.PutUint16(buf[offset:offset+2], u)
		offset += 2
	}
	// Trailing 2 bytes are already zero-initialized (NUL terminator for PrintName).
	return buf, nil
}
