package desktop

import (
	"debug/elf"
	"debug/macho"
	"debug/pe"
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"
)

// All three synthetic images have code at [0x1000, 0x1020). No toolchain,
// host executable, symbol file or platform-specific test runner is needed.
func TestRendererImage(t *testing.T) {
	for _, tc := range []struct {
		name string
		data []byte
		id   string
	}{
		{"ELF", rendererELFFixture(t), "000102030405060708090a0b0c0d0e0f10111213"},
		{"MachO", rendererMachFixture(t), "000102030405060708090a0b0c0d0e0f"},
		{"PE", rendererPEFixture(t), "030201000504070608090a0b0c0d0e0f1a"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r, ok := readRendererFixture(t, tc.data)
			if !ok || r.buildID != tc.id {
				t.Fatalf("got %q, ok=%t, want %q", r.buildID, ok, tc.id)
			}
			for _, offset := range []uint64{0x1000, 0x101f} {
				if !r.contains(offset) {
					t.Errorf("missing code at %#x", offset)
				}
			}
			for _, offset := range []uint64{0, 1, 0x400, 0xfff, 0x1020, 0x1040, 0x2000, 0x401000, 0x100001000, ^uint64(0)} {
				if r.contains(offset) {
					t.Errorf("accepted non-code offset %#x", offset)
				}
			}
			if _, ok := readRendererFixture(t, tc.data[:len(tc.data)-1]); ok {
				t.Error("accepted a truncated mapping")
			}
		})
	}
}

func TestRendererImageFileBackedCode(t *testing.T) {
	// A larger virtual size does not make the zero-filled tail executable code.
	data := rendererPEFixture(t)
	putRendererHeader(t, data[0x188+8:], uint32(0x300))
	r, ok := readRendererFixture(t, data)
	if !ok || !r.contains(0x11ff) || r.contains(0x1200) {
		t.Fatalf("incorrect PE raw extent %+v", r)
	}

	// PIE uses a zero base. The code address remains relative to the first load.
	data = rendererELFFixture(t)
	putRendererHeader(t, data[16:], uint16(elf.ET_DYN))
	putRendererHeader(t, data[64+16:], uint64(0x80))
	putRendererHeader(t, data[64+56+16:], uint64(0x1000))
	putRendererHeader(t, data[0x180+16:], uint64(0x300))
	putRendererHeader(t, data[0x1c0+16:], uint64(0x1000))
	putRendererHeader(t, data[0x200+16:], uint64(0x1040))
	if r, ok := readRendererFixture(t, data); !ok || !r.contains(0x1000) || r.contains(0x1020) {
		t.Fatalf("incorrect PIE extent %+v", r)
	}
}

func TestRendererImageRejectsInvalidBounds(t *testing.T) {
	for _, tc := range []struct {
		name string
		make func(*testing.T) []byte
		off  int
		bad  any
	}{
		{"ELF section table overflow", rendererELFFixture, 40, ^uint64(0) - 7},
		{"ELF note descriptor overrun", rendererELFFixture, 0x304, uint32(21)},
		{"ELF other note owner", rendererELFFixture, 0x30c, uint32(0)},
		{"ELF section outside load", rendererELFFixture, 0x1c0 + 32, uint64(0x101)},
		{"ELF empty code", rendererELFFixture, 0x1c0 + 32, uint64(0)},
		{"ELF non-executable load", rendererELFFixture, 64 + 56 + 4, uint32(elf.PF_R)},
		{"Mach-O oversized commands", rendererMachFixture, 20, ^uint32(0)},
		{"Mach-O missing UUID", rendererMachFixture, 32, uint32(0)},
		{"Mach-O short command", rendererMachFixture, 36, uint32(16)},
		{"Mach-O address below base", rendererMachFixture, 56 + 72 + 32, uint64(1)},
		{"Mach-O zero fill", rendererMachFixture, 56 + 72 + 64, uint32(0x80000001)},
		{"Mach-O non-instructions", rendererMachFixture, 56 + 72 + 64, uint32(0)},
		{"PE directory crosses section", rendererPEFixture, 0x98 + 112 + 6*8, uint32(0x21f0)},
		{"PE short CodeView", rendererPEFixture, 0x600 + 28 + 16, uint32(23)},
		{"PE wrapped record RVA", rendererPEFixture, 0x600 + 28 + 20, ^uint32(0) - 1},
		{"PE wrong signature", rendererPEFixture, 0x640, uint32(0)},
		{"PE code in headers", rendererPEFixture, 0x188 + 12, uint32(0)},
		{"PE code outside image", rendererPEFixture, 0x188 + 12, ^uint32(0) - 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			data := tc.make(t)
			putRendererHeader(t, data[tc.off:], tc.bad)
			if r, ok := readRendererFixture(t, data); ok || r.buildID != "" || r.contains(0x1000) {
				t.Fatalf("accepted malformed image %+v", r)
			}
		})
	}
	if _, ok := readRendererImage(t.TempDir()); ok {
		t.Error("accepted a directory")
	}
}

func readRendererFixture(t *testing.T, data []byte) (rendererImage, bool) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "renderer")
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	return readRendererImage(path)
}

func putRendererHeader(t *testing.T, dst []byte, v any) {
	t.Helper()
	if _, err := binary.Encode(dst, binary.LittleEndian, v); err != nil {
		t.Fatal(err)
	}
}

func rendererELFFixture(t *testing.T) []byte {
	data := make([]byte, 0x1100)
	h := elf.Header64{
		Type: uint16(elf.ET_EXEC), Machine: uint16(elf.EM_X86_64), Version: 1, Ehsize: 64,
		Phoff: 64, Phentsize: 56, Phnum: 2, Shoff: 0x100, Shentsize: 64, Shnum: 5, Shstrndx: 1,
	}
	copy(h.Ident[:], "\x7fELF\x02\x01\x01")
	putRendererHeader(t, data, h)
	putRendererHeader(t, data[64:], []elf.Prog64{
		{Type: 1, Flags: 4, Off: 0x80, Vaddr: 0x400080, Filesz: 0x300, Memsz: 0x300},
		{Type: 1, Flags: 5, Off: 0x1000, Vaddr: 0x401000, Filesz: 0x100, Memsz: 0x200},
	})
	names := "\x00.note.gnu.build-id\x00.text\x00.rodata\x00"
	copy(data[0x280:], names)
	putRendererHeader(t, data[0x100:], []elf.Section64{
		{},
		{Type: uint32(elf.SHT_STRTAB), Off: 0x280, Size: uint64(len(names))},
		{Name: 1, Type: uint32(elf.SHT_NOTE), Flags: 2, Addr: 0x400300, Off: 0x300, Size: 36},
		{Name: 20, Type: 1, Flags: 6, Addr: 0x401000, Off: 0x1000, Size: 0x20},
		{Name: 26, Type: 1, Flags: 2, Addr: 0x401040, Off: 0x1040, Size: 0x20},
	})
	putRendererHeader(t, data[0x300:], [3]uint32{4, 20, 3})
	copy(data[0x30c:], "GNU\x00")
	for i := range 20 {
		data[0x310+i] = byte(i)
	}
	return data
}

func rendererMachFixture(t *testing.T) []byte {
	data := make([]byte, 0x1100)
	putRendererHeader(t, data, macho.FileHeader{
		Magic: macho.Magic64, Cpu: macho.CpuArm64, Type: macho.TypeExec, Ncmd: 2, Cmdsz: 24 + 72 + 2*80,
	})
	putRendererHeader(t, data[32:], [2]uint32{0x1b, 24})
	for i := range 16 {
		data[40+i] = byte(i)
	}
	seg := macho.Segment64{
		Cmd: macho.LoadCmdSegment64, Len: 72 + 2*80, Addr: 0x100000000,
		Filesz: 0x1100, Memsz: 0x4000, Prot: 5, Maxprot: 5, Nsect: 2,
	}
	copy(seg.Name[:], "__TEXT")
	putRendererHeader(t, data[56:], seg)
	code := macho.Section64{Seg: seg.Name, Addr: seg.Addr + 0x1000, Size: 0x20, Offset: 0x1000, Flags: 0x80000400}
	copy(code.Name[:], "__text")
	strings := macho.Section64{Seg: seg.Name, Addr: seg.Addr + 0x1040, Size: 0x20, Offset: 0x1040, Flags: 2}
	copy(strings.Name[:], "__cstring")
	putRendererHeader(t, data[56+72:], []macho.Section64{code, strings})
	return data
}

func rendererPEFixture(t *testing.T) []byte {
	data := make([]byte, 0x800)
	copy(data, "MZ")
	putRendererHeader(t, data[0x3c:], uint32(0x80))
	copy(data[0x80:], "PE\x00\x00")
	putRendererHeader(t, data[0x84:], pe.FileHeader{
		Machine: pe.IMAGE_FILE_MACHINE_AMD64, NumberOfSections: 2, SizeOfOptionalHeader: 240,
		Characteristics: pe.IMAGE_FILE_EXECUTABLE_IMAGE,
	})
	opt := pe.OptionalHeader64{
		Magic: 0x20b, ImageBase: 0x140000000, NumberOfRvaAndSizes: 16,
		SizeOfImage: 0x3000, SizeOfHeaders: 0x400, SectionAlignment: 0x1000, FileAlignment: 0x200,
	}
	opt.DataDirectory[pe.IMAGE_DIRECTORY_ENTRY_DEBUG] = pe.DataDirectory{VirtualAddress: 0x2000, Size: 56}
	putRendererHeader(t, data[0x98:], opt)
	putRendererHeader(t, data[0x188:], []pe.SectionHeader32{
		{VirtualAddress: 0x1000, VirtualSize: 0x20, PointerToRawData: 0x400, SizeOfRawData: 0x200, Characteristics: 0x60000020},
		{VirtualAddress: 0x2000, VirtualSize: 0x200, PointerToRawData: 0x600, SizeOfRawData: 0x200, Characteristics: 0x40000040},
	})
	// Skip a non-CodeView entry and locate RSDS via RVA, not file offset.
	putRendererHeader(t, data[0x600+28:], [7]uint32{0, 0, 0, 2, 32, 0x2040, 0x640})
	copy(data[0x640:], "RSDS")
	for i := range 16 {
		data[0x644+i] = byte(i)
	}
	putRendererHeader(t, data[0x654:], uint32(0x1a))
	copy(data[0x658:], "app.pdb\x00")
	return data
}
