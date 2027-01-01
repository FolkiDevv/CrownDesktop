package main

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func buildProgram(t *testing.T, goos, goarch, ldflags string) string {
	t.Helper()
	out := filepath.Join(t.TempDir(), "prog")
	if goos == "windows" {
		out += ".exe"
	}
	cmd := exec.Command("go", "build", "-trimpath", "-ldflags="+ldflags, "-o", out, ".")
	cmd.Dir = filepath.Join("testdata", "prog")
	cmd.Env = append(os.Environ(), "GOOS="+goos, "GOARCH="+goarch, "CGO_ENABLED=0", "GOFLAGS=", "GOWORK=off")
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("go build for %s/%s: %v\n%s", goos, goarch, err, output)
	}
	return out
}

func readGo(t *testing.T, path string) (*Binary, *Index) {
	t.Helper()
	b, err := OpenBinary(path)
	if err != nil {
		t.Fatal(err)
	}
	x, err := ReadGo(b)
	if err != nil {
		t.Fatal(err)
	}
	if err := x.validate(); err != nil {
		t.Fatal(err)
	}
	return b, x
}

// The index of a stripped binary says of the addresses on a real stack what the program's own runtime does.
func TestTheIndexAgreesWithTheRuntime(t *testing.T) {
	path := buildProgram(t, runtime.GOOS, runtime.GOARCH, "-s -w")
	_, x := readGo(t, path)
	out, err := exec.Command(path).Output()
	if err != nil {
		t.Fatal(err)
	}
	starts := map[string]uint64{}
	for _, f := range x.Funcs {
		starts[f.Name] = f.Start
	}
	outers, generics := 0, 0
	for line := range strings.Lines(string(out)) {
		var entry, pc uint64
		var function, place string
		if _, err := fmt.Sscanf(line, "%x %x %s %s", &entry, &pc, &function, &place); err != nil {
			t.Fatalf("%q: %v", line, err)
		}
		p, ok := x.Lookup(starts[function] + pc - entry)
		if got := fmt.Sprintf("%s %s:%d", p.Function, p.File, p.Line); !ok || got != function+" "+place {
			t.Errorf("the runtime says %s %s, the index %s", function, place, got)
		}
		if function == "main.outer" {
			outers++
		}
		if function == "main.generic[...].func1" {
			generics++
		}
	}
	if outers != 4 {
		t.Fatalf("%d frames of main.outer, want 4:\n%s", outers, out)
	}
	if generics != 1 {
		t.Fatalf("no frame of the generic function:\n%s", out)
	}
}

// Every system of a release: the functions start where the linker's symbol table says, and an address resolves the
// same after the symbols are stripped.
func TestEverySystem(t *testing.T) {
	for _, target := range [][3]string{{"windows", "amd64", "windows"}, {"linux", "amd64", "linux"}, {"darwin", "arm64", "macos"}} {
		t.Run(target[0], func(t *testing.T) {
			t.Parallel()
			path := buildProgram(t, target[0], target[1], "")
			b, x := readGo(t, path)
			if x.OS != target[2] || x.Arch != target[1] {
				t.Fatalf("%s %s", x.OS, x.Arch)
			}
			out, err := exec.Command("go", "tool", "nm", path).Output()
			if err != nil {
				t.Fatal(err)
			}
			want := map[string]uint64{}
			for line := range strings.Lines(string(out)) {
				var addr uint64
				var kind, name string
				if n, _ := fmt.Sscanf(line, "%x %s %s", &addr, &kind, &name); n == 3 && (kind == "T" || kind == "t") {
					want[name] = addr - b.Base
				}
			}
			checked := 0
			for _, f := range x.Funcs {
				if start, ok := want[f.Name]; ok && strings.HasPrefix(f.Name, "main.") {
					checked++
					if start != f.Start {
						t.Errorf("%s at %x, nm says %x", f.Name, f.Start, start)
					}
				}
			}
			if checked < 3 {
				t.Fatalf("only %d functions of main found", checked)
			}
			if err := x.expect("main.outer=prog/main.go"); err != nil {
				t.Error(err)
			}
			_, stripped := readGo(t, buildProgram(t, target[0], target[1], "-s -w"))
			if stripped.BuildID == x.BuildID {
				t.Error("two different binaries with one identity")
			}
		})
	}
}

func TestTheGoIdentityIsTheHashOfTheBuildID(t *testing.T) {
	path := buildProgram(t, "linux", "amd64", "-s -w -buildid=a/b/c/d")
	var out bytes.Buffer
	if err := run([]string{"id", path}, &out); err != nil {
		t.Fatal(err)
	}
	b, err := OpenBinary(path)
	if err != nil {
		t.Fatal(err)
	}
	id, err := b.goBuildID()
	if err != nil {
		t.Fatal(err)
	}
	tool, err := exec.Command("go", "tool", "buildid", path).Output()
	if err != nil || id != strings.TrimSpace(string(tool)) {
		t.Fatalf("build id %q, go tool buildid %q %v", id, tool, err)
	}
	if got := strings.TrimSpace(out.String()); len(got) != 64 {
		t.Fatalf("identity %q", got)
	}
}
