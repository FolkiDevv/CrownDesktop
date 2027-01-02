package desktop

import (
	"bytes"
	"debug/elf"
	"debug/macho"
	"debug/pe"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

type rendererImage struct {
	buildID string
	code    []rendererRange
}

type rendererRange struct{ start, size uint64 }

func (r rendererImage) contains(offset uint64) bool {
	for _, s := range r.code {
		if offset != 0 && offset >= s.start && offset-s.start < s.size {
			return true
		}
	}
	return false
}

// The caller supplies the verified local renderer executable, never a path
// from a crash record. Keep the ID and the code ranges tied to one open file.
func readRendererImage(path string) (rendererImage, bool) {
	if !filepath.IsAbs(path) || strings.HasPrefix(filepath.ToSlash(path), "//") {
		return rendererImage{}, false
	}
	before, err := os.Lstat(path)
	if err != nil || !before.Mode().IsRegular() {
		return rendererImage{}, false
	}
	f, err := os.Open(path)
	if err != nil {
		return rendererImage{}, false
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !os.SameFile(before, info) || info.Size() < 64 {
		return rendererImage{}, false
	}
	b := rendererFile{f, uint64(info.Size())}
	var magic [4]byte
	if !b.read(0, &magic) {
		return rendererImage{}, false
	}
	var r rendererImage
	switch {
	case string(magic[:]) == elf.ELFMAG:
		r = b.elfImage()
	case binary.LittleEndian.Uint32(magic[:]) == macho.Magic64:
		r = b.machImage()
	case string(magic[:2]) == "MZ":
		r = b.peImage()
	}
	if len(r.code) == 0 || r.buildID == "" {
		return rendererImage{}, false
	}
	return r, true
}

// Decode only bounded tables using debug/* layouts. Opening a full object
// with debug/macho or debug/pe would also load symbols and relocations.
type rendererFile struct {
	f    io.ReaderAt
	size uint64
}

func (b rendererFile) read(off uint64, dst any) bool {
	n := binary.Size(dst)
	return n > 0 && n <= 1<<20 && off <= b.size && uint64(n) <= b.size-off &&
		binary.Read(io.NewSectionReader(b.f, int64(off), int64(n)), binary.LittleEndian, dst) == nil
}

// An instruction section must describe the same bytes in memory and on disk.
func (s rendererRange) mapped(addr, off, fileOff, size uint64) bool {
	return addr >= s.start && off >= fileOff && addr-s.start == off-fileOff &&
		size <= s.size && addr-s.start <= s.size-size
}

func (b rendererFile) elfImage() rendererImage {
	var h elf.Header64
	if !b.read(0, &h) || h.Ident[elf.EI_CLASS] != byte(elf.ELFCLASS64) || h.Ident[elf.EI_DATA] != byte(elf.ELFDATA2LSB) ||
		(elf.Type(h.Type) != elf.ET_EXEC && elf.Type(h.Type) != elf.ET_DYN) ||
		(elf.Machine(h.Machine) != elf.EM_X86_64 && elf.Machine(h.Machine) != elf.EM_AARCH64) ||
		h.Phentsize != 56 || h.Phnum > 128 || h.Shentsize != 64 || h.Shnum > 4096 || h.Shstrndx >= h.Shnum {
		return rendererImage{}
	}
	progs := make([]elf.Prog64, h.Phnum)
	sections := make([]elf.Section64, h.Shnum)
	if !b.read(h.Phoff, progs) || !b.read(h.Shoff, sections) {
		return rendererImage{}
	}
	base := ^uint64(0)
	for _, p := range progs {
		if elf.ProgType(p.Type) == elf.PT_LOAD {
			if p.Filesz > p.Memsz || p.Vaddr > ^uint64(0)-p.Memsz || p.Off > b.size || p.Filesz > b.size-p.Off {
				return rendererImage{}
			}
			base = min(base, p.Vaddr&^0xfff)
		}
	}
	names := sections[h.Shstrndx]
	if elf.SectionType(names.Type) != elf.SHT_STRTAB || names.Size > 1<<20 {
		return rendererImage{}
	}
	table := make([]byte, names.Size)
	if !b.read(names.Off, table) {
		return rendererImage{}
	}
	var r rendererImage
	for _, s := range sections {
		flags := elf.SectionFlag(s.Flags)
		if flags&elf.SHF_ALLOC == 0 || flags&elf.SHF_COMPRESSED != 0 || s.Size == 0 {
			continue
		}
		if elf.SectionType(s.Type) == elf.SHT_NOTE && uint64(s.Name) < names.Size &&
			bytes.HasPrefix(table[s.Name:], []byte(".note.gnu.build-id\x00")) {
			var note [16]byte
			if r.buildID != "" || s.Size < 16 || s.Off > b.size || s.Size > b.size-s.Off || !b.read(s.Off, &note) ||
				string(note[12:]) != "GNU\x00" || binary.LittleEndian.Uint32(note[:]) != 4 || binary.LittleEndian.Uint32(note[8:]) != 3 {
				return rendererImage{}
			}
			// NativeFrame.build_id accepts 16 to 64 hex digits. Never truncate an ID.
			n := binary.LittleEndian.Uint32(note[4:])
			if n < 8 || n > 32 || uint64(n) > s.Size-16 {
				return rendererImage{}
			}
			id := make([]byte, n)
			if !b.read(s.Off+16, id) {
				return rendererImage{}
			}
			r.buildID = hex.EncodeToString(id)
		}
		if flags&elf.SHF_EXECINSTR == 0 || elf.SectionType(s.Type) != elf.SHT_PROGBITS {
			continue
		}
		mapped := false
		for _, p := range progs {
			m := rendererRange{p.Vaddr, p.Filesz}
			if elf.ProgType(p.Type) == elf.PT_LOAD && elf.ProgFlag(p.Flags)&elf.PF_X != 0 && m.mapped(s.Addr, s.Off, p.Off, s.Size) {
				mapped = true
				break
			}
		}
		if !mapped {
			return rendererImage{}
		}
		r.code = append(r.code, rendererRange{s.Addr - base, s.Size})
	}
	return r
}

func (b rendererFile) machImage() rendererImage {
	var h macho.FileHeader
	if !b.read(0, &h) || h.Type != macho.TypeExec || (h.Cpu != macho.CpuAmd64 && h.Cpu != macho.CpuArm64) ||
		h.Ncmd > 4096 || h.Cmdsz > 1<<20 {
		return rendererImage{}
	}
	cmds := make([]byte, h.Cmdsz)
	if !b.read(32, cmds) { // 64-bit header includes one reserved word
		return rendererImage{}
	}
	var r rendererImage
	const lcUUID, vmExecute, instructions = 0x1b, 4, 0x80000000 | 0x400
	for range h.Ncmd {
		if len(cmds) < 8 {
			return rendererImage{}
		}
		n := binary.LittleEndian.Uint32(cmds[4:])
		if n < 8 || n%8 != 0 || n > uint32(len(cmds)) {
			return rendererImage{}
		}
		cmd := cmds[:n]
		cmds = cmds[n:]
		switch macho.LoadCmd(binary.LittleEndian.Uint32(cmd)) {
		case lcUUID:
			if n != 24 || r.buildID != "" {
				return rendererImage{}
			}
			r.buildID = hex.EncodeToString(cmd[8:])
		case macho.LoadCmdSegment64:
			var seg macho.Segment64
			k, err := binary.Decode(cmd, binary.LittleEndian, &seg)
			if err != nil || uint64(k)+80*uint64(seg.Nsect) != uint64(n) {
				return rendererImage{}
			}
			if string(bytes.TrimRight(seg.Name[:], "\x00")) != "__TEXT" || seg.Prot&vmExecute == 0 {
				continue
			}
			if seg.Offset != 0 || seg.Filesz > b.size || seg.Filesz > seg.Memsz || seg.Addr > ^uint64(0)-seg.Memsz {
				return rendererImage{}
			}
			m := rendererRange{seg.Addr, seg.Filesz}
			for data := cmd[k:]; len(data) > 0; data = data[80:] {
				var s macho.Section64
				if _, err := binary.Decode(data, binary.LittleEndian, &s); err != nil {
					return rendererImage{}
				}
				kind := s.Flags & 0xff
				if s.Seg != seg.Name || s.Flags&instructions == 0 || s.Size == 0 || kind == 1 || kind == 0xc || kind == 0x12 {
					continue
				}
				if !m.mapped(s.Addr, uint64(s.Offset), seg.Offset, s.Size) || s.Offset < 32+h.Cmdsz {
					return rendererImage{}
				}
				r.code = append(r.code, rendererRange{s.Addr - seg.Addr, s.Size})
			}
		}
	}
	if len(cmds) != 0 {
		return rendererImage{}
	}
	return r
}

func (b rendererFile) peImage() rendererImage {
	var off, signature uint32
	var h pe.FileHeader
	var opt pe.OptionalHeader64
	if !b.read(0x3c, &off) || off < 64 || !b.read(uint64(off), &signature) || signature != 0x4550 ||
		!b.read(uint64(off)+4, &h) || (h.Machine != pe.IMAGE_FILE_MACHINE_AMD64 && h.Machine != pe.IMAGE_FILE_MACHINE_ARM64) ||
		h.Characteristics&(pe.IMAGE_FILE_EXECUTABLE_IMAGE|pe.IMAGE_FILE_DLL) != pe.IMAGE_FILE_EXECUTABLE_IMAGE ||
		h.NumberOfSections > 96 || h.SizeOfOptionalHeader != 240 || !b.read(uint64(off)+24, &opt) ||
		opt.Magic != 0x20b || opt.NumberOfRvaAndSizes <= pe.IMAGE_DIRECTORY_ENTRY_DEBUG {
		return rendererImage{}
	}
	sections := make([]pe.SectionHeader32, h.NumberOfSections)
	sectionOff := uint64(off) + 24 + uint64(h.SizeOfOptionalHeader)
	if sectionOff+uint64(binary.Size(sections)) > uint64(opt.SizeOfHeaders) || !b.read(sectionOff, sections) {
		return rendererImage{}
	}
	var r rendererImage
	for _, s := range sections {
		if s.SizeOfRawData == 0 {
			continue
		}
		if s.PointerToRawData < opt.SizeOfHeaders || s.VirtualAddress < opt.SizeOfHeaders ||
			uint64(s.PointerToRawData)+uint64(s.SizeOfRawData) > b.size ||
			uint64(s.VirtualAddress)+uint64(s.VirtualSize) > uint64(opt.SizeOfImage) {
			return rendererImage{}
		}
		if s.Characteristics&pe.IMAGE_SCN_MEM_EXECUTE != 0 && s.VirtualSize != 0 {
			r.code = append(r.code, rendererRange{uint64(s.VirtualAddress), uint64(min(s.VirtualSize, s.SizeOfRawData))})
		}
	}
	// Both directory and CodeView use RVAs. Never follow a PDB path.
	readRVA := func(addr, size uint32, dst []byte) bool {
		for _, s := range sections {
			if addr >= s.VirtualAddress && uint64(addr-s.VirtualAddress)+uint64(size) <= uint64(min(s.VirtualSize, s.SizeOfRawData)) {
				return b.read(uint64(s.PointerToRawData)+uint64(addr-s.VirtualAddress), dst)
			}
		}
		return false
	}
	d := opt.DataDirectory[pe.IMAGE_DIRECTORY_ENTRY_DEBUG]
	if d.Size == 0 || d.Size%28 != 0 || d.Size > 28*256 {
		return rendererImage{}
	}
	entries := make([]byte, d.Size)
	if !readRVA(d.VirtualAddress, d.Size, entries) {
		return rendererImage{}
	}
	le := binary.LittleEndian
	for ; len(entries) >= 28; entries = entries[28:] {
		size := le.Uint32(entries[16:])
		var rec [24]byte
		if le.Uint32(entries[12:]) != 2 || size < 24 || !readRVA(le.Uint32(entries[20:]), size, rec[:]) || string(rec[:4]) != "RSDS" {
			continue
		}
		r.buildID = fmt.Sprintf("%08x%04x%04x%x%x", le.Uint32(rec[4:]), le.Uint16(rec[8:]),
			le.Uint16(rec[10:]), rec[12:20], le.Uint32(rec[20:]))
		break
	}
	return r
}
