package main

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"path/filepath"
	"strings"
)

// The Go runtime's own function table (pclntab), which a binary linked with -s -w keeps: the traceback needs it. The
// layouts are those of Go 1.20 to 1.27 (runtime/symtab.go: pcHeader, moduledata; runtime2.go: _func; symtabinl.go:
// inlinedCall). gotable_test.go builds a program with the current Go for every system and compares the index with the
// program itself, so a Go that moves a field fails there.

// pclntabMagic is abi.Go120PCLnTabMagic followed by the two zero bytes of pcHeader.
var pclntabMagic = []byte{0xf1, 0xff, 0xff, 0xff, 0, 0}

// Word offsets in moduledata: pcHeader, six slices of three words, findfunctab, then these.
const (
	mdFuncNames = 1
	mdCuTab     = 4
	mdFileTab   = 7
	mdPcTab     = 10
	mdPclnTable = 13
	mdFtab      = 16
	mdMinPC     = 20
	mdMaxPC     = 21
	mdText      = 22
	mdEText     = 23
	mdGoFunc    = 43
	mdTextMap   = 45
	mdWords     = 48
)

const (
	pcdataInlTreeIndex = 2
	funcdataInlTree    = 3
	funcHeaderSize     = 44
	inlinedCallSize    = 16
	noOffset           = ^uint32(0)
)

type goTable struct {
	b                                           *Binary
	quantum                                     uint64
	text, goFunc                                uint64
	names, cuTab, fileTab, pcTab, funcs, offset []byte
	count                                       int
}

// ReadGo builds the index of a Go binary from its pclntab.
func ReadGo(b *Binary) (*Index, error) {
	t, err := b.goTable()
	if err != nil {
		return nil, fmt.Errorf("%s: %w", b.path, err)
	}
	id, err := b.ID()
	if err != nil {
		return nil, err
	}
	x := &Index{BuildID: id, OS: b.OS, Arch: b.Arch, Module: filepath.Base(b.path)}
	files := &fileTable{}
	for i := range t.count {
		f, err := t.function(i, files)
		if err != nil {
			return nil, fmt.Errorf("%s: function %d: %w", b.path, i, err)
		}
		if f.End > f.Start {
			x.Funcs = append(x.Funcs, f)
		}
	}
	x.Files = files.names
	return x, nil
}

// goTable finds runtime.firstmoduledata: in its own section, or (a PE has none) as the words that point to the
// pclntab header and hold consistent bounds of the text.
func (b *Binary) goTable() (*goTable, error) {
	for _, name := range []string{".go.module", "__go_module"} {
		if s := b.section(name); s != nil {
			return b.goTableAt(s.data)
		}
	}
	for _, s := range b.sections {
		for from := 0; ; {
			i := bytes.Index(s.data[from:], pclntabMagic)
			if i < 0 {
				break
			}
			header := s.addr + uint64(from+i)
			from += i + 1
			if header%8 != 0 {
				continue
			}
			if t := b.goTableFor(header); t != nil {
				return t, nil
			}
		}
	}
	return nil, fmt.Errorf("no runtime.moduledata: not a Go binary of a known layout")
}

func (b *Binary) goTableFor(header uint64) *goTable {
	word := binary.LittleEndian.AppendUint64(nil, header)
	for _, s := range b.sections {
		for from := 0; ; {
			i := bytes.Index(s.data[from:], word)
			if i < 0 {
				break
			}
			if t, err := b.goTableAt(s.data[from+i:]); err == nil {
				return t
			}
			from += i + 1
		}
	}
	return nil
}

func (b *Binary) goTableAt(module []byte) (*goTable, error) {
	if len(module) < mdWords*8 {
		return nil, fmt.Errorf("moduledata is cut")
	}
	address := func(word int) uint64 { return b.pointer(module[word*8:]) }
	number := func(word int) uint64 { return binary.LittleEndian.Uint64(module[word*8:]) }
	slice := func(word, size int) ([]byte, error) {
		data, ok := b.at(address(word))
		n := number(word + 1)
		if !ok || n > uint64(len(data)/size) {
			return nil, fmt.Errorf("moduledata word %d is not a slice", word)
		}
		return data[:n*uint64(size)], nil
	}
	header, ok := b.at(address(0))
	if !ok || len(header) < 8 || !bytes.HasPrefix(header, pclntabMagic) || header[7] != 8 {
		return nil, fmt.Errorf("unknown pclntab")
	}
	t := &goTable{b: b, quantum: uint64(header[6]), text: address(mdText), goFunc: address(mdGoFunc)}
	if t.quantum == 0 || t.text > address(mdMinPC) || address(mdMinPC) >= address(mdMaxPC) ||
		address(mdMaxPC) > address(mdEText) || number(mdTextMap+1) > 1 {
		return nil, fmt.Errorf("unknown moduledata")
	}
	for _, table := range []struct {
		to   *[]byte
		word int
		size int
	}{{&t.names, mdFuncNames, 1}, {&t.cuTab, mdCuTab, 4}, {&t.fileTab, mdFileTab, 1}, {&t.pcTab, mdPcTab, 1},
		{&t.funcs, mdPclnTable, 1}, {&t.offset, mdFtab, 8}} {
		data, err := slice(table.word, table.size)
		if err != nil {
			return nil, err
		}
		*table.to = data
	}
	// The last entry of ftab only ends the one before it.
	t.count = len(t.offset)/8 - 1
	if t.count < 1 {
		return nil, fmt.Errorf("no functions")
	}
	return t, nil
}

// step is a run of addresses with one value: up to end (an offset from the function's entry).
type step struct {
	end   uint64
	value int32
}

func (t *goTable) function(i int, files *fileTable) (Func, error) {
	u32 := binary.LittleEndian.Uint32
	entry, end := uint64(u32(t.offset[i*8:])), uint64(u32(t.offset[i*8+8:]))
	at := uint64(u32(t.offset[i*8+4:]))
	if at+funcHeaderSize > uint64(len(t.funcs)) || end < entry {
		return Func{}, fmt.Errorf("outside the table")
	}
	raw := t.funcs[at:]
	if uint64(u32(raw)) != entry {
		return Func{}, fmt.Errorf("the entry differs from the table's")
	}
	name, ok := text(t.names, uint64(u32(raw[4:])))
	if !ok {
		return Func{}, fmt.Errorf("no name")
	}
	f := Func{Start: t.text + entry - t.b.Base, End: t.text + end - t.b.Base, Name: cutName(printedName(name))}
	if f.Name == "" {
		f.Name = "?"
	}
	dataCount, unit, funcDataCount := uint64(u32(raw[28:])), uint64(u32(raw[32:])), uint64(raw[43])
	if uint64(len(raw)) < funcHeaderSize+4*(dataCount+funcDataCount) {
		return Func{}, fmt.Errorf("cut")
	}
	lines, err := t.steps(u32(raw[24:]))
	if err != nil {
		return Func{}, err
	}
	sources, err := t.steps(u32(raw[20:]))
	if err != nil {
		return Func{}, err
	}
	var inlined []step
	var tree []byte
	if dataCount > pcdataInlTreeIndex && funcDataCount > funcdataInlTree {
		offset := u32(raw[funcHeaderSize+4*(dataCount+funcdataInlTree):])
		if offset != noOffset {
			if inlined, err = t.steps(u32(raw[funcHeaderSize+4*pcdataInlTreeIndex:])); err != nil {
				return Func{}, err
			}
			tree, _ = t.b.at(t.goFunc + uint64(offset))
		}
	}
	// A position starts where any of the three values changes.
	for pc := uint64(0); pc < end-entry; {
		next := end - entry
		for _, steps := range [][]step{lines, sources, inlined} {
			if _, until := valueAt(steps, pc); until > pc {
				next = min(next, until)
			}
		}
		site := pc
		for depth := 0; ; depth++ {
			index, _ := valueAt(inlined, site)
			if index < 0 {
				break
			}
			call := uint64(index) * inlinedCallSize
			if depth > 1000 || call+inlinedCallSize > uint64(len(tree)) {
				return Func{}, fmt.Errorf("broken inline tree")
			}
			site = uint64(u32(tree[call+8:]))
		}
		line, _ := valueAt(lines, site)
		source, _ := valueAt(sources, site)
		path := ""
		if slot := (unit + uint64(source)) * 4; line > 0 && source >= 0 && slot+4 <= uint64(len(t.cuTab)) {
			if offset := u32(t.cuTab[slot:]); offset != noOffset {
				path, _ = text(t.fileTab, uint64(offset))
			}
		}
		if path == "" {
			f.addRow(pc, 0, 0)
		} else {
			f.addRow(pc, int(line), files.number(cutName(path)))
		}
		pc = next
	}
	return f, nil
}

// steps decodes a pc-value table (runtime.step): pairs of a zig-zag value delta and a pc delta.
func (t *goTable) steps(offset uint32) ([]step, error) {
	if offset == 0 {
		return nil, nil
	}
	if uint64(offset) >= uint64(len(t.pcTab)) {
		return nil, fmt.Errorf("pc-value table outside")
	}
	data := t.pcTab[offset:]
	var out []step
	value, pc := int32(-1), uint64(0)
	for first := true; ; first = false {
		delta, n := binary.Uvarint(data)
		if n <= 0 {
			return nil, fmt.Errorf("pc-value table is cut")
		}
		if delta == 0 && !first {
			return out, nil
		}
		data = data[n:]
		width, n := binary.Uvarint(data)
		if n <= 0 {
			return nil, fmt.Errorf("pc-value table is cut")
		}
		data = data[n:]
		value += int32(-(uint32(delta) & 1) ^ (uint32(delta) >> 1))
		pc += width * t.quantum
		out = append(out, step{end: pc, value: value})
	}
}

// valueAt is the value at pc and the end of its run; -1 without one.
func valueAt(steps []step, pc uint64) (int32, uint64) {
	for lo, hi := 0, len(steps); lo < hi; {
		mid := (lo + hi) / 2
		if steps[mid].end <= pc {
			lo = mid + 1
		} else if mid > lo {
			hi = mid
			if steps[mid-1].end <= pc {
				return steps[mid].value, steps[mid].end
			}
		} else {
			return steps[mid].value, steps[mid].end
		}
	}
	return -1, 0
}

// text is the NUL-terminated string at an offset.
func text(table []byte, offset uint64) (string, bool) {
	if offset >= uint64(len(table)) {
		return "", false
	}
	end := bytes.IndexByte(table[offset:], 0)
	if end < 0 {
		return "", false
	}
	return string(table[offset : offset+uint64(end)]), true
}

// printedName is a function's name as the traceback of a crash has it: the type arguments of a generic function, whole
// struct types with their tags in the table, are "[...]" (funcNameForPrint of the Go runtime).
func printedName(name string) string {
	from := strings.IndexByte(name, '[')
	to := strings.LastIndexByte(name, ']')
	if from < 0 || to <= from {
		return name
	}
	return name[:from] + "[...]" + name[to+1:]
}
