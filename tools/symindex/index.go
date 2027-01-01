package main

import (
	"bufio"
	"fmt"
	"io"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode"
)

// FormatVersion is the second word of the header line. Raise it on any change the backend parser must know about
// (crown-telemetry, src/crashes/desktop_symbols.rs).
const FormatVersion = 1

// maxName is the longest function name kept, in characters: CrashEvent's NativeFrame.function. C++ templates make
// names of several thousand.
const maxName = 300

// Index names the addresses of one binary. Every address is an offset from the module's load address, the rel_pc of a
// crash event.
type Index struct {
	BuildID string // the identity of the exact binary, see BinaryID
	OS      string // windows, linux, macos
	Arch    string // GOARCH: amd64, arm64
	Module  string // the file name of the binary
	Funcs   []Func // sorted by Start, not overlapping
	Files   []string
}

// Func holds the addresses [Start, End). Rows are its source positions, sorted by address.
type Func struct {
	Start, End uint64
	Name       string
	Rows       []Row
}

// Row says that the code from Off (an offset from the function's start) up to the next row belongs to a line of a file
// (an index into Index.Files). Line 0: unknown. The position is always one in the function itself: for code inlined
// into it, the line of the outermost call.
type Row struct {
	Off  uint64
	Line int
	File int
}

var (
	buildIDPattern = regexp.MustCompile(`^[0-9a-f]{32,64}$`)
	wordPattern    = regexp.MustCompile(`^[A-Za-z0-9._-]{1,64}$`)
)

// Write writes the index as text:
//
//	crownsym 1 build-id=<hex> os=<os> arch=<arch> module=<file name>
//	<start hex> <end hex> <function name>
//	+<hex offset from the previous row, the first from the function's start> <line> <file number>
//	...
//	@<path of file 0>
//	@<path of file 1>
//
// Hex is lowercase without 0x and without leading zeros. The rows of a function follow its line; the files come last,
// so a reader that looks up a few addresses keeps none of them in memory. Lines end with "\n".
func (x *Index) Write(w io.Writer) error {
	if err := x.validate(); err != nil {
		return err
	}
	bw := bufio.NewWriter(w)
	fmt.Fprintf(bw, "crownsym %d build-id=%s os=%s arch=%s module=%s\n", FormatVersion, x.BuildID, x.OS, x.Arch, x.Module)
	for _, f := range x.Funcs {
		fmt.Fprintf(bw, "%x %x %s\n", f.Start, f.End, f.Name)
		prev := uint64(0)
		for _, r := range f.Rows {
			fmt.Fprintf(bw, "+%x %d %d\n", r.Off-prev, r.Line, r.File)
			prev = r.Off
		}
	}
	for _, f := range x.Files {
		fmt.Fprintf(bw, "@%s\n", f)
	}
	return bw.Flush()
}

// Parse reads what Write wrote, with the checks of the backend.
func Parse(r io.Reader) (*Index, error) {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64*1024), 1<<20)
	if !sc.Scan() {
		return nil, fmt.Errorf("empty index")
	}
	x, err := parseHeader(sc.Text())
	if err != nil {
		return nil, err
	}
	for n := 2; sc.Scan(); n++ {
		if err := x.parseLine(sc.Text()); err != nil {
			return nil, fmt.Errorf("line %d: %w", n, err)
		}
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	return x, x.validate()
}

func parseHeader(line string) (*Index, error) {
	fields := strings.Split(line, " ")
	if len(fields) != 6 || fields[0] != "crownsym" || fields[1] != strconv.Itoa(FormatVersion) {
		return nil, fmt.Errorf("not a crownsym %d header: %q", FormatVersion, line)
	}
	x := &Index{}
	for i, field := range []struct {
		key string
		to  *string
	}{{"build-id", &x.BuildID}, {"os", &x.OS}, {"arch", &x.Arch}, {"module", &x.Module}} {
		value, ok := strings.CutPrefix(fields[2+i], field.key+"=")
		if !ok {
			return nil, fmt.Errorf("header field %q is not %s=", fields[2+i], field.key)
		}
		*field.to = value
	}
	return x, nil
}

func (x *Index) parseLine(line string) error {
	if path, ok := strings.CutPrefix(line, "@"); ok {
		x.Files = append(x.Files, path)
		return nil
	}
	if len(x.Files) > 0 {
		return fmt.Errorf("a function after the files")
	}
	fields := strings.SplitN(line, " ", 3)
	if len(fields) != 3 {
		return fmt.Errorf("want three fields, got %q", line)
	}
	if off, ok := strings.CutPrefix(fields[0], "+"); ok {
		if len(x.Funcs) == 0 {
			return fmt.Errorf("a row before the first function")
		}
		f := &x.Funcs[len(x.Funcs)-1]
		delta, err1 := strconv.ParseUint(off, 16, 64)
		ln, err2 := strconv.Atoi(fields[1])
		file, err3 := strconv.Atoi(fields[2])
		if err1 != nil || err2 != nil || err3 != nil {
			return fmt.Errorf("bad row %q", line)
		}
		if n := len(f.Rows); n > 0 {
			delta += f.Rows[n-1].Off
		}
		f.Rows = append(f.Rows, Row{Off: delta, Line: ln, File: file})
		return nil
	}
	start, err1 := strconv.ParseUint(fields[0], 16, 64)
	end, err2 := strconv.ParseUint(fields[1], 16, 64)
	if err1 != nil || err2 != nil {
		return fmt.Errorf("bad function %q", line)
	}
	x.Funcs = append(x.Funcs, Func{Start: start, End: end, Name: fields[2]})
	return nil
}

func (x *Index) validate() error {
	if !buildIDPattern.MatchString(x.BuildID) {
		return fmt.Errorf("bad build-id %q", x.BuildID)
	}
	for _, word := range []string{x.OS, x.Arch, x.Module} {
		if !wordPattern.MatchString(word) {
			return fmt.Errorf("bad header value %q", word)
		}
	}
	if len(x.Funcs) == 0 {
		return fmt.Errorf("no functions")
	}
	for i, f := range x.Funcs {
		if !cleanText(f.Name) {
			return fmt.Errorf("function at %x: bad name %q", f.Start, f.Name)
		}
		if f.End <= f.Start {
			return fmt.Errorf("function %s: end %x is not after start %x", f.Name, f.End, f.Start)
		}
		if i > 0 && f.Start < x.Funcs[i-1].End {
			return fmt.Errorf("function %s at %x overlaps %s", f.Name, f.Start, x.Funcs[i-1].Name)
		}
		for j, r := range f.Rows {
			if r.Off >= f.End-f.Start || (j > 0 && r.Off <= f.Rows[j-1].Off) {
				return fmt.Errorf("function %s: row at +%x out of order or outside", f.Name, r.Off)
			}
			if r.Line < 0 || r.File < 0 || (r.Line > 0 && r.File >= len(x.Files)) {
				return fmt.Errorf("function %s: bad position %d of file %d", f.Name, r.Line, r.File)
			}
		}
	}
	for _, f := range x.Files {
		if !cleanText(f) {
			return fmt.Errorf("bad file name %q", f)
		}
	}
	return nil
}

func cleanText(s string) bool { return s != "" && strings.IndexFunc(s, unicode.IsControl) < 0 }

// Position is what Lookup found.
type Position struct {
	Function string
	Offset   uint64
	File     string // "" when the line is unknown
	Line     int
}

// Lookup names the address rel, false when no function holds it.
func (x *Index) Lookup(rel uint64) (Position, bool) {
	i := sort.Search(len(x.Funcs), func(i int) bool { return x.Funcs[i].End > rel })
	if i == len(x.Funcs) || x.Funcs[i].Start > rel {
		return Position{}, false
	}
	f := x.Funcs[i]
	p := Position{Function: f.Name, Offset: rel - f.Start}
	if j := sort.Search(len(f.Rows), func(j int) bool { return f.Rows[j].Off > p.Offset }); j > 0 {
		if r := f.Rows[j-1]; r.Line > 0 {
			p.File, p.Line = x.Files[r.File], r.Line
		}
	}
	return p, true
}

func (p Position) String() string {
	s := fmt.Sprintf("%s+%#x", p.Function, p.Offset)
	if p.Line > 0 {
		s += fmt.Sprintf(" (%s:%d)", p.File, p.Line)
	}
	return s
}

// fileTable numbers the files of an index in the order of their first use.
type fileTable struct {
	numbers map[string]int
	names   []string
}

func (t *fileTable) number(name string) int {
	if n, ok := t.numbers[name]; ok {
		return n
	}
	if t.numbers == nil {
		t.numbers = map[string]int{}
	}
	n := len(t.names)
	t.numbers[name] = n
	t.names = append(t.names, name)
	return n
}

// addRow appends a position, leaving out one that repeats the position before it.
func (f *Func) addRow(off uint64, line, file int) {
	if line <= 0 {
		line, file = 0, 0
	}
	if n := len(f.Rows); n > 0 {
		last := &f.Rows[n-1]
		if last.Line == line && last.File == file {
			return
		}
		if last.Off == off {
			last.Line, last.File = line, file
			return
		}
	} else if line == 0 {
		return
	}
	f.Rows = append(f.Rows, Row{Off: off, Line: line, File: file})
}

// cutName makes a symbol name fit a crash event's function field.
func cutName(name string) string {
	name = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, strings.ToValidUTF8(name, "?"))
	if runes := []rune(name); len(runes) > maxName {
		return string(runes[:maxName-1]) + "…"
	}
	return name
}
