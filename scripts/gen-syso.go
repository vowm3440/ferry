//go:build ignore

// Command gen-syso compiles a Windows ICO and application manifest into a
// deterministic amd64 COFF .syso object file with zero external tool dependencies.
//
// Usage:
//   go run ./scripts/gen-syso.go -ico build/ferry.ico -manifest build/Ferry.exe.manifest -version 0.4.0 -out cmd/ferry/ferry_windows_amd64.syso
package main

import (
	"bytes"
	"encoding/binary"
	"flag"
	"fmt"
	"os"
	"regexp"
	"strings"
)

const (
	rtIcon      uint32 = 3
	rtGroupIcon uint32 = 14
	rtManifest  uint32 = 24
	langEnUS    uint32 = 0x0409
)

type resItem struct {
	id   uint32
	data []byte
}

type resTypeGroup struct {
	typeID uint32
	items  []resItem
}

var (
	semverCoreRe = regexp.MustCompile(`^(\d+)\.(\d+)\.(\d+)`)
	asmVersionRe = regexp.MustCompile(`(<assemblyIdentity\b[^>]*\bversion=")[^"]+(")`)
)

func main() {
	icoPath := flag.String("ico", "build/ferry.ico", "path to Windows .ico file")
	manifestPath := flag.String("manifest", "build/Ferry.exe.manifest", "path to Win32 application manifest XML")
	version := flag.String("version", "0.4.0", "SemVer version string to stamp into manifest")
	outPath := flag.String("out", "cmd/ferry/ferry_windows_amd64.syso", "output .syso path")
	flag.Parse()

	icoBytes, err := os.ReadFile(*icoPath)
	if err != nil {
		fatalf("read ico: %v", err)
	}
	manifestBytes, err := os.ReadFile(*manifestPath)
	if err != nil {
		fatalf("read manifest: %v", err)
	}
	icons, groupIcon, err := parseICO(icoBytes)
	if err != nil {
		fatalf("parse ico: %v", err)
	}
	manifestBytes = stampManifestVersion(manifestBytes, *version)

	groups := []resTypeGroup{
		{typeID: rtIcon, items: icons},
		{typeID: rtGroupIcon, items: []resItem{{id: 1, data: groupIcon}}},
		{typeID: rtManifest, items: []resItem{{id: 1, data: manifestBytes}}},
	}
	coff := buildCOFF(groups)
	if err := os.WriteFile(*outPath, coff, 0o644); err != nil {
		fatalf("write syso: %v", err)
	}
}

func fatalf(format string, args ...any) {
	fmt.Fprintf(os.Stderr, format+"\n", args...)
	os.Exit(1)
}

func stampManifestVersion(raw []byte, version string) []byte {
	m := semverCoreRe.FindStringSubmatch(strings.TrimSpace(version))
	if len(m) != 4 {
		return raw
	}
	winVer := fmt.Sprintf("%s.%s.%s.0", m[1], m[2], m[3])
	return asmVersionRe.ReplaceAll(raw, []byte("${1}"+winVer+"${2}"))
}

func parseICO(raw []byte) ([]resItem, []byte, error) {
	if len(raw) < 6 {
		return nil, nil, fmt.Errorf("ico too short")
	}
	reserved := binary.LittleEndian.Uint16(raw[0:2])
	typ := binary.LittleEndian.Uint16(raw[2:4])
	count := int(binary.LittleEndian.Uint16(raw[4:6]))
	if reserved != 0 || typ != 1 || count == 0 {
		return nil, nil, fmt.Errorf("invalid ico header")
	}
	if len(raw) < 6+count*16 {
		return nil, nil, fmt.Errorf("truncated ico directory")
	}
	var grp bytes.Buffer
	grp.Write(raw[0:6])
	items := make([]resItem, 0, count)
	for i := 0; i < count; i++ {
		entry := raw[6+i*16 : 6+(i+1)*16]
		size := binary.LittleEndian.Uint32(entry[8:12])
		offset := binary.LittleEndian.Uint32(entry[12:16])
		if uint64(offset)+uint64(size) > uint64(len(raw)) || size == 0 {
			return nil, nil, fmt.Errorf("ico entry %d out of bounds", i+1)
		}
		id := uint32(i + 1)
		items = append(items, resItem{id: id, data: append([]byte(nil), raw[offset:offset+size]...)})
		grp.Write(entry[0:12])
		_ = binary.Write(&grp, binary.LittleEndian, uint16(id))
	}
	return items, grp.Bytes(), nil
}

func buildRsrcSection(groups []resTypeGroup) ([]byte, []uint32) {
	// Precompute offsets for all 3 directory levels + data entries + payloads.
	totalItems := 0
	for _, g := range groups {
		totalItems += len(g.items)
	}
	level1Size := uint32(16 + len(groups)*8)
	level2Offsets := make([]uint32, len(groups))
	cursor := level1Size
	for i, g := range groups {
		level2Offsets[i] = cursor
		cursor += uint32(16 + len(g.items)*8)
	}
	level3Offsets := make([]uint32, totalItems)
	for i := 0; i < totalItems; i++ {
		level3Offsets[i] = cursor
		cursor += 16 + 8
	}
	dataEntryOffsets := make([]uint32, totalItems)
	for i := 0; i < totalItems; i++ {
		dataEntryOffsets[i] = cursor
		cursor += 16
	}
	payloadOffsets := make([]uint32, totalItems)
	idx := 0
	for _, g := range groups {
		for _, item := range g.items {
			payloadOffsets[idx] = cursor
			cursor += align4(uint32(len(item.data)))
			idx++
		}
	}

	var buf bytes.Buffer
	writeResDir(&buf, uint16(len(groups)))
	for i, g := range groups {
		writeResEntry(&buf, g.typeID, 0x80000000|level2Offsets[i])
	}
	itemIdx := 0
	for _, g := range groups {
		writeResDir(&buf, uint16(len(g.items)))
		for _, item := range g.items {
			writeResEntry(&buf, item.id, 0x80000000|level3Offsets[itemIdx])
			itemIdx++
		}
	}
	for i := 0; i < totalItems; i++ {
		writeResDir(&buf, 1)
		writeResEntry(&buf, langEnUS, dataEntryOffsets[i])
	}
	relocs := make([]uint32, 0, totalItems)
	itemIdx = 0
	for _, g := range groups {
		for _, item := range g.items {
			relocs = append(relocs, dataEntryOffsets[itemIdx])
			_ = binary.Write(&buf, binary.LittleEndian, payloadOffsets[itemIdx])
			_ = binary.Write(&buf, binary.LittleEndian, uint32(len(item.data)))
			_ = binary.Write(&buf, binary.LittleEndian, uint32(0))
			_ = binary.Write(&buf, binary.LittleEndian, uint32(0))
			itemIdx++
		}
	}
	for _, g := range groups {
		for _, item := range g.items {
			buf.Write(item.data)
			for buf.Len()%4 != 0 {
				buf.WriteByte(0)
			}
		}
	}
	return buf.Bytes(), relocs
}

func writeResDir(buf *bytes.Buffer, idEntries uint16) {
	_ = binary.Write(buf, binary.LittleEndian, uint32(0)) // Characteristics
	_ = binary.Write(buf, binary.LittleEndian, uint32(0)) // TimeDateStamp
	_ = binary.Write(buf, binary.LittleEndian, uint16(0)) // MajorVersion
	_ = binary.Write(buf, binary.LittleEndian, uint16(0)) // MinorVersion
	_ = binary.Write(buf, binary.LittleEndian, uint16(0)) // NumberOfNamedEntries
	_ = binary.Write(buf, binary.LittleEndian, idEntries) // NumberOfIdEntries
}

func writeResEntry(buf *bytes.Buffer, id, offset uint32) {
	_ = binary.Write(buf, binary.LittleEndian, id)
	_ = binary.Write(buf, binary.LittleEndian, offset)
}

func align4(n uint32) uint32 {
	return (n + 3) &^ 3
}

func buildCOFF(groups []resTypeGroup) []byte {
	rsrc, relocs := buildRsrcSection(groups)
	const headerAndSection = 20 + 40
	ptrToRelocs := uint32(headerAndSection + len(rsrc))
	ptrToSymTab := ptrToRelocs + uint32(len(relocs)*10)

	var out bytes.Buffer
	// IMAGE_FILE_HEADER (20 bytes)
	_ = binary.Write(&out, binary.LittleEndian, uint16(0x8664)) // IMAGE_FILE_MACHINE_AMD64
	_ = binary.Write(&out, binary.LittleEndian, uint16(1))      // NumberOfSections
	_ = binary.Write(&out, binary.LittleEndian, uint32(0))      // TimeDateStamp
	_ = binary.Write(&out, binary.LittleEndian, ptrToSymTab)    // PointerToSymbolTable
	_ = binary.Write(&out, binary.LittleEndian, uint32(1))      // NumberOfSymbols
	_ = binary.Write(&out, binary.LittleEndian, uint16(0))      // SizeOfOptionalHeader
	_ = binary.Write(&out, binary.LittleEndian, uint16(0))      // Characteristics

	// IMAGE_SECTION_HEADER (40 bytes)
	out.Write([]byte{'.', 'r', 's', 'r', 'c', 0, 0, 0})
	_ = binary.Write(&out, binary.LittleEndian, uint32(0))                 // VirtualSize
	_ = binary.Write(&out, binary.LittleEndian, uint32(0))                 // VirtualAddress
	_ = binary.Write(&out, binary.LittleEndian, uint32(len(rsrc)))         // SizeOfRawData
	_ = binary.Write(&out, binary.LittleEndian, uint32(headerAndSection))  // PointerToRawData
	_ = binary.Write(&out, binary.LittleEndian, ptrToRelocs)               // PointerToRelocations
	_ = binary.Write(&out, binary.LittleEndian, uint32(0))                 // PointerToLinenumbers
	_ = binary.Write(&out, binary.LittleEndian, uint16(len(relocs)))       // NumberOfRelocations
	_ = binary.Write(&out, binary.LittleEndian, uint16(0))                 // NumberOfLinenumbers
	_ = binary.Write(&out, binary.LittleEndian, uint32(0x40000040))        // CNT_INITIALIZED_DATA | MEM_READ

	// Section data
	out.Write(rsrc)

	// Relocations (IMAGE_REL_AMD64_ADDR32NB = 0x0003)
	for _, off := range relocs {
		_ = binary.Write(&out, binary.LittleEndian, off)
		_ = binary.Write(&out, binary.LittleEndian, uint32(0))
		_ = binary.Write(&out, binary.LittleEndian, uint16(0x0003))
	}

	// Symbol table: 1 section symbol for .rsrc (18 bytes)
	out.Write([]byte{'.', 'r', 's', 'r', 'c', 0, 0, 0})
	_ = binary.Write(&out, binary.LittleEndian, uint32(0)) // Value
	_ = binary.Write(&out, binary.LittleEndian, int16(1))  // SectionNumber (1-based)
	_ = binary.Write(&out, binary.LittleEndian, uint16(0)) // Type
	out.WriteByte(3)                                       // IMAGE_SYM_CLASS_STATIC
	out.WriteByte(0)                                       // NumberOfAuxSymbols

	// Empty string table (size = 4)
	_ = binary.Write(&out, binary.LittleEndian, uint32(4))
	return out.Bytes()
}
