package main

import (
	"bytes"
	"compress/gzip"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const symFile = `MODULE windows x86_64 0C0871FF8F8D4745BE11EB19FD931F421 Crown.pdb
INFO CODE_ID 6B3617DB2C3C000 Crown.exe
FILE 0 D:\a\CrownDesktop\CrownDesktop\src\ui\mainwindow.cpp
FILE 1 D:\a\CrownDesktop\CrownDesktop\Qt\include\QtCore\qstring.h
FILE 2 C:\VC\include\memory
INLINE_ORIGIN 0 QString::at(int)
INLINE_ORIGIN 1 QString::data()
FUNC 1000 40 0 MainWindow::refresh(QString const&)
INLINE 0 12 0 0 1010 10 1028 4
INLINE 1 300 1 1 1014 4
1000 10 10 0
1010 4 299 1
1014 4 41 1
1018 8 301 1
1020 8 13 0
1028 4 299 1
1030 10 20 0
FUNC m 1040 10 0 folded()
1040 10 7 2
FUNC 1040 10 0 alsoFolded()
PUBLIC 1008 0 insideAFunction
PUBLIC 1060 0 qt_public
PUBLIC m 1080 0 qt_last
STACK CFI INIT 1000 40 .cfa: $rsp 8 +
`

func clientIndex(t *testing.T) *Index {
	t.Helper()
	x, err := ReadBreakpad(strings.NewReader(symFile), `D:\a\CrownDesktop\CrownDesktop`)
	if err != nil {
		t.Fatal(err)
	}
	return x
}

func TestABreakpadFileBecomesAnIndex(t *testing.T) {
	x := clientIndex(t)
	x.Module = "Crown.exe"
	var out bytes.Buffer
	if err := x.Write(&out); err != nil {
		t.Fatal(err)
	}
	want := `crownsym 1 build-id=0c0871ff8f8d4745be11eb19fd931f421 os=windows arch=amd64 module=Crown.exe
1000 1040 MainWindow::refresh(QString const&)
+0 10 0
+10 12 0
+10 13 0
+8 12 0
+4 0 0
+4 20 0
1040 1050 folded()
+0 7 1
1060 1080 qt_public
1080 11080 qt_last
@src/ui/mainwindow.cpp
@C:/VC/include/memory
`
	if out.String() != want {
		t.Fatalf("got\n%swant\n%s", out.String(), want)
	}
	again, err := Parse(strings.NewReader(want))
	if err != nil {
		t.Fatal(err)
	}
	for rel, want := range map[uint64]string{
		0x1000: "MainWindow::refresh(QString const&)+0x0 (src/ui/mainwindow.cpp:10)",
		0x1017: "MainWindow::refresh(QString const&)+0x17 (src/ui/mainwindow.cpp:12)",
		0x1029: "MainWindow::refresh(QString const&)+0x29 (src/ui/mainwindow.cpp:12)",
		0x102d: "MainWindow::refresh(QString const&)+0x2d",
		0x103f: "MainWindow::refresh(QString const&)+0x3f (src/ui/mainwindow.cpp:20)",
		0x1060: "qt_public+0x0",
	} {
		if p, ok := again.Lookup(rel); !ok || p.String() != want {
			t.Errorf("%x: %q, want %q", rel, p, want)
		}
	}
	for _, rel := range []uint64{0, 0xfff, 0x1050, 0x11080} {
		if p, ok := again.Lookup(rel); ok {
			t.Errorf("%x is in no function, got %q", rel, p)
		}
	}
}

// dump_syms names an ELF by its GNU build ID and a Mach-O by LC_UUID in INFO CODE_ID.
func TestTheIdentityOfELFAndMachOIsTheCodeID(t *testing.T) {
	for system, want := range map[string]string{"Linux x86_64": "linux amd64", "Mac arm64": "macos arm64"} {
		x, err := ReadBreakpad(strings.NewReader("MODULE "+system+" 688617EEFD2D75F8BED30A4308BE9F7D0 Crown\n"+
			"INFO CODE_ID EE1786682DFDF875BED30A4308BE9F7D61863934\nFUNC 1 1 0 f\n"), "")
		if err != nil {
			t.Fatal(err)
		}
		if x.BuildID != "ee1786682dfdf875bed30a4308be9f7d61863934" || x.OS+" "+x.Arch != want {
			t.Errorf("%s %s %s", x.BuildID, x.OS, x.Arch)
		}
	}
}

func TestALongTemplateNameIsCut(t *testing.T) {
	name := cutName(strings.Repeat("я", 400) + "\t")
	if n := len([]rune(name)); n != maxName || !strings.HasSuffix(name, "…") {
		t.Fatalf("%d characters", n)
	}
}

func TestBrokenIndexesAreRefused(t *testing.T) {
	header := "crownsym 1 build-id=0c0871ff8f8d4745be11eb19fd931f421 os=windows arch=amd64 module=Crown.exe\n"
	for _, text := range []string{
		"",
		header,
		strings.Replace(header, "crownsym 1", "crownsym 2", 1) + "1 2 f\n",
		strings.Replace(header, "0c08", "0C08", 1) + "1 2 f\n",
		header + "2 1 f\n",
		header + "1 5 f\n4 6 g\n",
		header + "1 5 f\n+4 1 0\n@a\n",
		header + "1 5 f\n+0 1 0\n+0 2 0\n@a\n",
		header + "1 5 f\n+0 1 1\n@a\n",
		header + "+0 1 0\n1 5 f\n@a\n",
		header + "1 5 f\n@a\n5 6 g\n",
	} {
		if _, err := Parse(strings.NewReader(text)); err == nil {
			t.Errorf("accepted %q", text)
		}
	}
}

// Debug information of another build, or none at all, never becomes the index of a binary.
func TestTheClientIndexNeedsItsOwnDebugInformation(t *testing.T) {
	dir := t.TempDir()
	binary := buildProgram(t, "linux", "amd64", "-s -w")
	b, err := OpenBinary(binary)
	if err != nil {
		t.Fatal(err)
	}
	id, err := b.ID()
	if err != nil {
		t.Fatal(err)
	}
	sym, out := filepath.Join(dir, "prog.sym"), filepath.Join(dir, "prog.gz")
	write := func(id string) {
		text := "MODULE Linux x86_64 0 prog\nINFO CODE_ID " + id + "\nFILE 0 /w/src/a.cpp\nFUNC 10 10 0 run()\n10 10 5 0\n"
		if err := os.WriteFile(sym, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	build := func(expect string) error {
		return run([]string{"client", "-sym", sym, "-root", "/w", "-expect", expect, "-o", out, binary}, &bytes.Buffer{})
	}
	write(strings.Repeat("ab", 20))
	if err := build("run=src/a.cpp"); err == nil {
		t.Fatal("took the debug information of another build")
	}
	write(id)
	if err := build("stop=src/a.cpp"); err == nil {
		t.Fatal("wrote an index without the expected function")
	}
	if _, err := os.Stat(out); err == nil {
		t.Fatal("a refused index was written")
	}
	if err := build("run=src/a.cpp"); err != nil {
		t.Fatal(err)
	}
	var found bytes.Buffer
	if err := run([]string{"lookup", out, "0x12", "0x40"}, &found); err != nil {
		t.Fatal(err)
	}
	if want := "prog+0x12 run()+0x2 (src/a.cpp:5)\nprog+0x40 ??\n"; found.String() != want {
		t.Fatalf("got %q, want %q", found.String(), want)
	}
	first, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	if err := build("run=src/a.cpp"); err != nil {
		t.Fatal(err)
	}
	if second, _ := os.ReadFile(out); !bytes.Equal(first, second) {
		t.Fatal("the same binary gave two different files")
	}
	if _, err := gzip.NewReader(bytes.NewReader(first)); err != nil {
		t.Fatal(err)
	}
}
