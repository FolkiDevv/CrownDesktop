package crash

import (
	"bytes"
	"debug/elf"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sync"
)

// image is what the core knows of its own binary, the same file as the crashed core's: the module name of the
// frames, runtime.goexit's offset from the module's base and the Go build ID.
type image struct {
	module    string
	goexitRel uint64
	anchored  bool
	buildID   string
}

// selfImage is read once; tests replace it with the image of the binary that wrote their stderr.
var selfImage = sync.OnceValue(readImage)

func readImage() image {
	self := image{module: "core"}
	path, err := os.Executable()
	if err == nil {
		self.module = cut(filepath.Base(path), maxModule)
		self.buildID = readBuildID(path)
	}
	if base, ok := moduleBase(); ok {
		if entry := goexitEntry(); entry > base {
			self.goexitRel, self.anchored = uint64(entry-base), true
		}
	}
	return self
}

// goexitEntry is runtime.goexit's entry in this process: the bottom frame of every goroutine.
func goexitEntry() uintptr {
	found := make(chan uintptr, 1)
	go func() {
		pcs := make([]uintptr, 64)
		n := runtime.Callers(0, pcs)
		for _, pc := range pcs[:n] {
			if f := runtime.FuncForPC(pc); f != nil && f.Name() == "runtime.goexit" {
				found <- f.Entry()
				return
			}
		}
		found <- 0
	}()
	return <-found
}

// buildIDRe is CrashEvent.build_id for a Go build ID: two to four parts.
var buildIDRe = regexp.MustCompile(`^[A-Za-z0-9_=-]{1,64}(/[A-Za-z0-9_=-]{1,64}){1,3}$`)

// goBuildIDPrefix starts the Go build ID the linker writes at the start of the text of every format (cmd/internal/
// buildid); maxBuildIDScan covers the headers before it.
var goBuildIDPrefix = []byte("\xff Go build ID: \"")

const maxBuildIDScan = 2 << 20

// readBuildID is the Go build ID of the binary at path (what go tool buildid prints), "" when it has none.
func readBuildID(path string) string {
	if exe, err := elf.Open(path); err == nil {
		defer exe.Close()
		return elfBuildID(exe)
	}
	file, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer file.Close()
	head, err := io.ReadAll(io.LimitReader(file, maxBuildIDScan))
	if err != nil {
		return ""
	}
	return buildIDIn(head)
}

// elfBuildID reads the note an ELF binary keeps the Go build ID in: name "Go", type 4.
func elfBuildID(exe *elf.File) string {
	section := exe.Section(".note.go.buildid")
	if section == nil {
		return ""
	}
	note, err := section.Data()
	if err != nil || len(note) < 16 {
		return ""
	}
	order := exe.ByteOrder
	nameSize, descSize, kind := order.Uint32(note), order.Uint32(note[4:]), order.Uint32(note[8:])
	descStart := 12 + (uint64(nameSize)+3)&^3
	if kind != 4 || nameSize != 4 || string(note[12:15]) != "Go\x00" || descStart+uint64(descSize) > uint64(len(note)) {
		return ""
	}
	id := string(note[descStart : descStart+uint64(descSize)])
	if !buildIDRe.MatchString(id) {
		return ""
	}
	return id
}

func buildIDIn(head []byte) string {
	i := bytes.Index(head, goBuildIDPrefix)
	if i < 0 {
		return ""
	}
	rest := head[i+len(goBuildIDPrefix):]
	end := bytes.IndexByte(rest, '"')
	if end < 0 {
		return ""
	}
	id := string(rest[:end])
	if !buildIDRe.MatchString(id) {
		return ""
	}
	return id
}
