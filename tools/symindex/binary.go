package main

import (
	"bytes"
	"crypto/sha256"
	"debug/buildinfo"
	"debug/elf"
	"debug/macho"
	"debug/pe"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"regexp"
)

// Binary is an executable of a release: its system and its bytes by address. Addresses are virtual addresses of the
// file; Base is the one the module loads at, so address-Base is a crash event's rel_pc.
type Binary struct {
	OS, Arch string
	Base     uint64
	IsGo     bool
	path     string
	elf      *elf.File
	pe       *pe.File
	macho    *macho.File
	sections []section
	// chained: pointers in the data are dyld chained fixups (Mach-O), see pointer.
	chained bool
}

type section struct {
	name string
	addr uint64
	data []byte
}

// OpenBinary reads an x64 PE, an x64 ELF or an arm64 Mach-O executable.
func OpenBinary(path string) (*Binary, error) {
	b := &Binary{path: path}
	// Everything needed is read here: no file stays open.
	defer func() {
		if b.pe != nil {
			b.pe.Close()
		}
		if b.elf != nil {
			b.elf.Close()
		}
		if b.macho != nil {
			b.macho.Close()
		}
	}()
	_, err := buildinfo.ReadFile(path)
	b.IsGo = err == nil
	arch := ""
	if b.pe, err = pe.Open(path); err == nil {
		header, ok := b.pe.OptionalHeader.(*pe.OptionalHeader64)
		if !ok {
			return nil, fmt.Errorf("%s: not a 64-bit PE", path)
		}
		b.OS, b.Base = "windows", header.ImageBase
		arch = map[uint16]string{pe.IMAGE_FILE_MACHINE_AMD64: "amd64", pe.IMAGE_FILE_MACHINE_ARM64: "arm64"}[b.pe.Machine]
		for _, s := range b.pe.Sections {
			data, err := s.Data()
			if err != nil {
				return nil, fmt.Errorf("%s: %s: %w", path, s.Name, err)
			}
			b.sections = append(b.sections, section{s.Name, b.Base + uint64(s.VirtualAddress), data})
		}
	} else if b.elf, err = elf.Open(path); err == nil {
		b.OS = "linux"
		arch = map[elf.Machine]string{elf.EM_X86_64: "amd64", elf.EM_AARCH64: "arm64"}[b.elf.Machine]
		// The lowest mapping, whole pages: 0 for a position-independent executable.
		b.Base = ^uint64(0)
		for _, p := range b.elf.Progs {
			if p.Type == elf.PT_LOAD {
				b.Base = min(b.Base, p.Vaddr&^0xfff)
			}
		}
		for _, s := range b.elf.Sections {
			if s.Flags&elf.SHF_ALLOC == 0 || s.Type == elf.SHT_NOBITS {
				continue
			}
			data, err := s.Data()
			if err != nil {
				return nil, fmt.Errorf("%s: %s: %w", path, s.Name, err)
			}
			b.sections = append(b.sections, section{s.Name, s.Addr, data})
		}
	} else if b.macho, err = macho.Open(path); err == nil {
		b.OS = "macos"
		arch = map[macho.Cpu]string{macho.CpuAmd64: "amd64", macho.CpuArm64: "arm64"}[b.macho.Cpu]
		text := b.macho.Segment("__TEXT")
		if text == nil {
			return nil, fmt.Errorf("%s: no __TEXT segment", path)
		}
		b.Base = text.Addr
		b.chained = b.loadCommand(lcDyldChainedFixups) != nil
		for _, s := range b.macho.Sections {
			// 1, 0xc, 0x12: zero-filled sections, which have no bytes in the file.
			if kind := s.Flags & 0xff; kind == 1 || kind == 0xc || kind == 0x12 {
				continue
			}
			data, err := s.Data()
			if err != nil {
				return nil, fmt.Errorf("%s: %s: %w", path, s.Name, err)
			}
			b.sections = append(b.sections, section{s.Name, s.Addr, data})
		}
	} else {
		return nil, fmt.Errorf("%s: not a PE, ELF or 64-bit Mach-O executable", path)
	}
	if arch == "" {
		return nil, fmt.Errorf("%s: unsupported architecture", path)
	}
	b.Arch = arch
	return b, nil
}

const (
	lcUUID              = 0x1b
	lcDyldChainedFixups = 0x80000034
)

func (b *Binary) loadCommand(command uint32) []byte {
	for _, load := range b.macho.Loads {
		if raw := load.Raw(); len(raw) >= 8 && b.macho.ByteOrder.Uint32(raw) == command {
			return raw
		}
	}
	return nil
}

func (b *Binary) section(name string) *section {
	for i := range b.sections {
		if b.sections[i].name == name {
			return &b.sections[i]
		}
	}
	return nil
}

// at is the bytes from a virtual address to the end of its section.
func (b *Binary) at(addr uint64) ([]byte, bool) {
	for _, s := range b.sections {
		if addr >= s.addr && addr-s.addr < uint64(len(s.data)) {
			return s.data[addr-s.addr:], true
		}
	}
	return nil, false
}

// pointer decodes a pointer stored in the file. In a Mach-O with chained fixups (DYLD_CHAINED_PTR_64_OFFSET) it is an
// offset from the image's start in the low 36 bits, the rest links the fixups.
func (b *Binary) pointer(raw []byte) uint64 {
	v := binary.LittleEndian.Uint64(raw)
	if b.chained && v != 0 {
		return b.Base + v&(1<<36-1)
	}
	return v
}

// ID is the identity of this exact binary, as the crash events of Crown carry or imply it: lowercase hex,
//   - a Go binary: SHA-256 of its Go build ID, which has characters a URL path cannot;
//   - a PE: the GUID and the age of its PDB, as Breakpad writes them;
//   - an ELF: the GNU build ID;
//   - a Mach-O: LC_UUID.
//
// The client reads the same bytes of its own image (src/crown/telemetry/CrashRecord.cpp).
func (b *Binary) ID() (string, error) {
	switch {
	case b.IsGo:
		id, err := b.goBuildID()
		if err != nil {
			return "", err
		}
		sum := sha256.Sum256([]byte(id))
		return hex.EncodeToString(sum[:]), nil
	case b.pe != nil:
		return b.pdbID()
	case b.elf != nil:
		note, ok := b.note(".note.gnu.build-id", "GNU", 3)
		if !ok {
			return "", fmt.Errorf("%s: no GNU build ID", b.path)
		}
		return hex.EncodeToString(note), nil
	default:
		raw := b.loadCommand(lcUUID)
		if len(raw) < 24 {
			return "", fmt.Errorf("%s: no LC_UUID", b.path)
		}
		return hex.EncodeToString(raw[8:24]), nil
	}
}

func (b *Binary) note(name, owner string, kind uint32) ([]byte, bool) {
	s := b.section(name)
	if s == nil || len(s.data) < 12 {
		return nil, false
	}
	nameSize, size := binary.LittleEndian.Uint32(s.data), binary.LittleEndian.Uint32(s.data[4:])
	start := 12 + (uint64(nameSize)+3)&^3
	if binary.LittleEndian.Uint32(s.data[8:]) != kind || start+uint64(size) > uint64(len(s.data)) ||
		!bytes.HasPrefix(s.data[12:], []byte(owner+"\x00")) {
		return nil, false
	}
	return s.data[start : start+uint64(size)], true
}

var goBuildIDPattern = regexp.MustCompile(` Go build ID: "([A-Za-z0-9_=/-]{1,260})"\n`)

// goBuildID is what go tool buildid prints: a note of an ELF, else a string at the start of the text.
func (b *Binary) goBuildID() (string, error) {
	if b.elf != nil {
		if note, ok := b.note(".note.go.buildid", "Go", 4); ok {
			return string(note), nil
		}
		return "", fmt.Errorf("%s: no Go build ID", b.path)
	}
	for _, name := range []string{".text", "__text"} {
		if s := b.section(name); s != nil {
			if m := goBuildIDPattern.FindSubmatch(s.data); m != nil {
				return string(m[1]), nil
			}
		}
	}
	return "", fmt.Errorf("%s: no Go build ID", b.path)
}

// pdbID reads the CodeView record ("RSDS", GUID, age) of the debug directory.
func (b *Binary) pdbID() (string, error) {
	header := b.pe.OptionalHeader.(*pe.OptionalHeader64)
	directory := header.DataDirectory[pe.IMAGE_DIRECTORY_ENTRY_DEBUG]
	entries, ok := b.at(b.Base + uint64(directory.VirtualAddress))
	if directory.Size == 0 || !ok || uint64(len(entries)) < uint64(directory.Size) {
		return "", fmt.Errorf("%s: no debug directory", b.path)
	}
	for entry := entries[:directory.Size]; len(entry) >= 28; entry = entry[28:] {
		const codeView = 2
		if binary.LittleEndian.Uint32(entry[12:]) != codeView {
			continue
		}
		record, ok := b.at(b.Base + uint64(binary.LittleEndian.Uint32(entry[20:])))
		if !ok || len(record) < 24 || string(record[:4]) != "RSDS" {
			continue
		}
		guid := record[4:20]
		return fmt.Sprintf("%08x%04x%04x%x%x", binary.LittleEndian.Uint32(guid), binary.LittleEndian.Uint16(guid[4:]),
			binary.LittleEndian.Uint16(guid[6:]), guid[8:], binary.LittleEndian.Uint32(record[20:])), nil
	}
	return "", fmt.Errorf("%s: no PDB identity", b.path)
}
