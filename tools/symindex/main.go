// Command symindex writes the symbol index of one binary of a CrownDesktop release for the telemetry backend, which
// names the addresses of desktop crashes by it (docs/agents/release.md, «Символы падений»).
//
//	symindex core -o <index.gz> <ThroneCore>
//	    of the Go core, from the function table every Go binary carries
//	symindex client -sym <file.sym> -root <checkout> -o <index.gz> <Crown>
//	    of the Qt client, from the Breakpad file dump_syms --inlines made of its PDB, dSYM or debug file; fails when
//	    that is the debug information of another build than the binary
//	symindex id <binary>
//	    the identity the index is stored under
//	symindex lookup <index.gz> <rel_pc>...
//	    the function and the line of addresses
//
// core and client take -expect '<function>=<file>' (repeatable): without that function in that file the index is not
// written. An index without lines looks valid, so the caller names a function it must know.
//
// The format is described at Index.Write, the identities at Binary.ID.
package main

import (
	"bytes"
	"compress/gzip"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

func main() {
	if err := run(os.Args[1:], os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "symindex:", err)
		os.Exit(1)
	}
}

type expectations []string

func (e *expectations) String() string     { return strings.Join(*e, ",") }
func (e *expectations) Set(s string) error { *e = append(*e, s); return nil }

func run(args []string, stdout io.Writer) error {
	if len(args) == 0 {
		return fmt.Errorf("usage: symindex core|client|id|lookup ...")
	}
	command := args[0]
	flags := flag.NewFlagSet("symindex "+command, flag.ContinueOnError)
	var expect expectations
	out := flags.String("o", "", "the index to write, gzip")
	sym := flags.String("sym", "", "client: the Breakpad symbol file")
	root := flags.String("root", "", "client: the checkout the binary was built in, cut off its paths")
	flags.Var(&expect, "expect", "fail unless this function=file is in the index")
	if err := flags.Parse(args[1:]); err != nil {
		return err
	}
	switch {
	case command == "id" && flags.NArg() == 1:
		b, err := OpenBinary(flags.Arg(0))
		if err != nil {
			return err
		}
		id, err := b.ID()
		if err == nil {
			_, err = fmt.Fprintln(stdout, id)
		}
		return err
	case command == "lookup" && flags.NArg() > 1:
		return lookup(flags.Arg(0), flags.Args()[1:], stdout)
	case (command == "core" || command == "client" && *sym != "") && *out != "" && flags.NArg() == 1:
		b, err := OpenBinary(flags.Arg(0))
		if err != nil {
			return err
		}
		var x *Index
		if command == "core" {
			x, err = ReadGo(b)
		} else {
			x, err = readClient(b, *sym, *root)
		}
		if err != nil {
			return err
		}
		for _, e := range expect {
			if err := x.expect(e); err != nil {
				return err
			}
		}
		return x.save(*out, stdout)
	}
	return fmt.Errorf("bad arguments for %q, see the package comment", command)
}

func readClient(b *Binary, sym, root string) (*Index, error) {
	file, err := os.Open(sym)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	x, err := ReadBreakpad(file, root)
	if err != nil {
		return nil, err
	}
	id, err := b.ID()
	if err != nil {
		return nil, err
	}
	if x.BuildID != id || x.OS != b.OS || x.Arch != b.Arch {
		return nil, fmt.Errorf("%s is %s %s %s, its debug information is of %s %s %s", b.path, b.OS, b.Arch, id, x.OS,
			x.Arch, x.BuildID)
	}
	x.Module = filepath.Base(b.path)
	return x, nil
}

// expect checks "<function>=<file>": a function whose name starts so has a line in exactly this file. A -root that does
// not match the build leaves absolute paths, which the backend would not take for Crown's own code.
func (x *Index) expect(want string) error {
	name, file, ok := strings.Cut(want, "=")
	if !ok {
		return fmt.Errorf("-expect wants function=file, got %q", want)
	}
	for _, f := range x.Funcs {
		if !strings.HasPrefix(f.Name, name) {
			continue
		}
		for _, r := range f.Rows {
			if r.Line > 0 && x.Files[r.File] == file {
				return nil
			}
		}
	}
	return fmt.Errorf("no %s with lines of %s: the debug information is missing or incomplete", name, file)
}

func (x *Index) save(path string, stdout io.Writer) error {
	var packed bytes.Buffer
	// No name and no time in the gzip header: the same binary gives the same file.
	gz, err := gzip.NewWriterLevel(&packed, gzip.BestCompression)
	if err != nil {
		return err
	}
	if err := x.Write(gz); err != nil {
		return err
	}
	if err := gz.Close(); err != nil {
		return err
	}
	rows := 0
	for _, f := range x.Funcs {
		rows += len(f.Rows)
	}
	fmt.Fprintf(stdout, "%s %s %s %s: %d functions, %d positions, %d files, %d bytes\n", x.Module, x.OS, x.Arch,
		x.BuildID, len(x.Funcs), rows, len(x.Files), packed.Len())
	return os.WriteFile(path, packed.Bytes(), 0o644)
}

func lookup(path string, addresses []string, stdout io.Writer) error {
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	defer file.Close()
	gz, err := gzip.NewReader(file)
	if err != nil {
		return err
	}
	x, err := Parse(gz)
	if err != nil {
		return err
	}
	for _, s := range addresses {
		rel, err := strconv.ParseUint(strings.TrimPrefix(strings.ToLower(s), "0x"), 16, 64)
		if err != nil {
			return fmt.Errorf("bad address %q", s)
		}
		found := "??"
		if p, ok := x.Lookup(rel); ok {
			found = p.String()
		}
		if _, err := fmt.Fprintf(stdout, "%s+%#x %s\n", x.Module, rel, found); err != nil {
			return err
		}
	}
	return nil
}
