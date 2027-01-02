package main

import (
	"bufio"
	"fmt"
	"io"
	"sort"
	"strconv"
	"strings"
)

// maxPublic bounds a PUBLIC symbol, which carries no size: it ends at the next symbol, or here.
const maxPublic = 64 << 10

type breakpadFunc struct {
	Func
	public  bool
	lines   []span
	inlines []span // the calls inlined directly into the function, at their call sites
}

// span is a range of addresses with one source position; file is a number of the .sym file.
type span struct {
	start, end uint64
	line       int
	file       string
}

// ReadBreakpad reads the Breakpad symbol file dump_syms --inlines writes from a PDB, a dSYM or an ELF debug file, and
// returns its functions, files and identity (the module's debug identifier, or the code identifier where that is the
// binary's own: the GNU build ID, LC_UUID). Paths under root, the checkout the binary was built in, become relative to
// it with forward slashes; the others stay whole.
func ReadBreakpad(r io.Reader, root string) (*Index, error) {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 1<<20), 64<<20)
	x := &Index{}
	paths := map[string]string{}
	var funcs []breakpadFunc
	current := -1
	for n := 1; sc.Scan(); n++ {
		line := sc.Text()
		kind, rest, _ := strings.Cut(line, " ")
		var err error
		switch kind {
		case "MODULE":
			err = x.readModule(rest)
		case "INFO":
			if id, ok := strings.CutPrefix(rest, "CODE_ID "); ok && x.OS != "windows" {
				x.BuildID = strings.ToLower(strings.TrimSpace(id))
			}
		case "FILE":
			number, path, _ := strings.Cut(rest, " ")
			paths[number] = relativePath(path, root)
		case "FUNC":
			var f Func
			if f, err = readSymbol(rest, true); err == nil {
				funcs = append(funcs, breakpadFunc{Func: f})
				current = len(funcs) - 1
				if f.End == f.Start {
					funcs, current = funcs[:len(funcs)-1], -1
				}
			}
		case "PUBLIC":
			var f Func
			if f, err = readSymbol(rest, false); err == nil {
				funcs = append(funcs, breakpadFunc{Func: f, public: true})
				current = -1
			}
		case "INLINE":
			if current >= 0 {
				funcs[current].inlines, err = readInline(rest, funcs[current].inlines)
			}
		case "INLINE_ORIGIN", "STACK", "":
		default:
			if current < 0 {
				continue
			}
			var s span
			if s, err = readLine(line); err == nil {
				funcs[current].lines = append(funcs[current].lines, s)
			}
		}
		if err != nil {
			return nil, fmt.Errorf("symbol file, line %d: %w", n, err)
		}
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	x.build(funcs, paths)
	return x, nil
}

// readModule reads "<os> <arch> <debug id> <name>".
func (x *Index) readModule(rest string) error {
	fields := strings.SplitN(rest, " ", 4)
	if len(fields) != 4 {
		return fmt.Errorf("bad MODULE %q", rest)
	}
	oses := map[string]string{"windows": "windows", "linux": "linux", "mac": "macos"}
	arches := map[string]string{"x86_64": "amd64", "arm64": "arm64"}
	x.OS, x.Arch = oses[strings.ToLower(fields[0])], arches[fields[1]]
	if x.OS == "" || x.Arch == "" {
		return fmt.Errorf("unknown system %s %s", fields[0], fields[1])
	}
	x.BuildID = strings.ToLower(fields[2])
	return nil
}

// readSymbol reads "[m] <address> [<size>] <parameter size> <name>" of FUNC (sized) and PUBLIC.
func readSymbol(rest string, sized bool) (Func, error) {
	rest = strings.TrimPrefix(rest, "m ")
	count := 3
	if sized {
		count = 4
	}
	fields := strings.SplitN(rest, " ", count)
	if len(fields) != count {
		return Func{}, fmt.Errorf("bad symbol %q", rest)
	}
	start, err := strconv.ParseUint(fields[0], 16, 64)
	if err != nil {
		return Func{}, err
	}
	f := Func{Start: start, End: start, Name: cutName(fields[count-1])}
	if sized {
		size, err := strconv.ParseUint(fields[1], 16, 64)
		if err != nil {
			return Func{}, err
		}
		f.End += size
	}
	return f, nil
}

// readLine reads "<address> <size> <line> <file number>".
func readLine(line string) (span, error) {
	fields := strings.Fields(line)
	if len(fields) != 4 {
		return span{}, fmt.Errorf("bad line record %q", line)
	}
	start, err1 := strconv.ParseUint(fields[0], 16, 64)
	size, err2 := strconv.ParseUint(fields[1], 16, 64)
	number, err3 := strconv.Atoi(fields[2])
	if err1 != nil || err2 != nil || err3 != nil {
		return span{}, fmt.Errorf("bad line record %q", line)
	}
	return span{start: start, end: start + size, line: number, file: fields[3]}, nil
}

// readInline adds the ranges of "<depth> <call line> <call file> <origin> [<address> <size>]+" when the call is
// written in the function itself (depth 0); the deeper ones lie inside those.
func readInline(rest string, to []span) ([]span, error) {
	fields := strings.Fields(rest)
	if len(fields) < 6 || len(fields)%2 != 0 {
		return to, fmt.Errorf("bad INLINE %q", rest)
	}
	if fields[0] != "0" {
		return to, nil
	}
	number, err := strconv.Atoi(fields[1])
	if err != nil {
		return to, err
	}
	for i := 4; i < len(fields); i += 2 {
		start, err1 := strconv.ParseUint(fields[i], 16, 64)
		size, err2 := strconv.ParseUint(fields[i+1], 16, 64)
		if err1 != nil || err2 != nil {
			return to, fmt.Errorf("bad INLINE %q", rest)
		}
		to = append(to, span{start: start, end: start + size, line: number, file: fields[2]})
	}
	return to, nil
}

func (x *Index) build(funcs []breakpadFunc, paths map[string]string) {
	// A sized function goes before a public symbol at the same address, and the first of equals stays.
	sort.SliceStable(funcs, func(i, j int) bool {
		if funcs[i].Start != funcs[j].Start {
			return funcs[i].Start < funcs[j].Start
		}
		return !funcs[i].public && funcs[j].public
	})
	files := &fileTable{}
	for i := range funcs {
		f := &funcs[i]
		last := len(x.Funcs) - 1
		if last >= 0 && f.Start < x.Funcs[last].End {
			continue // the same address, or a symbol inside a sized function
		}
		if f.public {
			f.End = f.Start + maxPublic
		}
		for j := i + 1; j < len(funcs); j++ {
			// A sized function keeps its size over the public symbols inside it.
			if funcs[j].Start > f.Start && (f.public || !funcs[j].public) {
				f.End = min(f.End, funcs[j].Start)
				break
			}
		}
		if f.Name == "" {
			continue
		}
		f.positions(paths, files)
		x.Funcs = append(x.Funcs, f.Func)
	}
	x.Files = files.names
}

// positions merges the line records with the call sites of inlined code, which win: a row names a line of the function.
func (f *breakpadFunc) positions(paths map[string]string, files *fileTable) {
	byStart := func(s []span) { sort.SliceStable(s, func(i, j int) bool { return s[i].start < s[j].start }) }
	byStart(f.lines)
	byStart(f.inlines)
	edges := make([]uint64, 0, 2*(len(f.lines)+len(f.inlines)))
	for _, spans := range [][]span{f.lines, f.inlines} {
		for _, s := range spans {
			edges = append(edges, s.start, s.end)
		}
	}
	sort.Slice(edges, func(i, j int) bool { return edges[i] < edges[j] })
	at := func(spans []span, next *int, addr uint64) (span, bool) {
		for *next < len(spans) && spans[*next].end <= addr {
			*next++
		}
		if *next < len(spans) && spans[*next].start <= addr {
			return spans[*next], true
		}
		return span{}, false
	}
	line, inline := 0, 0
	for i, addr := range edges {
		if (i > 0 && addr == edges[i-1]) || addr < f.Start || addr >= f.End {
			continue
		}
		s, ok := at(f.inlines, &inline, addr)
		if !ok {
			s, ok = at(f.lines, &line, addr)
		}
		path := paths[s.file]
		if !ok || path == "" || s.line <= 0 {
			f.addRow(addr-f.Start, 0, 0)
			continue
		}
		f.addRow(addr-f.Start, s.line, files.number(path))
	}
}

// relativePath is path inside root with forward slashes, or the whole path with forward slashes.
func relativePath(path, root string) string {
	path = cutName(strings.ReplaceAll(path, `\`, "/"))
	root = strings.TrimSuffix(strings.ReplaceAll(root, `\`, "/"), "/")
	if root != "" && len(path) > len(root)+1 && strings.EqualFold(path[:len(root)], root) && path[len(root)] == '/' {
		return path[len(root)+1:]
	}
	return path
}
