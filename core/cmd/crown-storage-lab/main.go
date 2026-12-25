// crown-storage-lab drives core/crown/desktop/storage against a real Qt build in a disposable VM (#299, #310):
// Qt -> Go (lock, return point, change) -> Qt. It works only on synthetic fixtures copied into a fresh scratch
// directory it marked itself, and prints ids, verdicts and hash prefixes, never setting values or credentials.
package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"ThroneCore/crown/desktop/storage"
)

// Exit codes the harness keys on.
const (
	exitOK      = 0
	exitFail    = 1
	exitUsage   = 2
	exitBlocked = 3 // Begin refused: nothing was changed
	exitBusy    = 4 // another owner holds the directory: nothing was written
	exitRefused = 5 // not a lab directory
)

func main() { os.Exit(run(os.Args[1:], os.Stdout, time.Now)) }

func run(args []string, out io.Writer, now func() time.Time) int {
	if len(args) == 0 {
		fmt.Fprintln(out, "usage: crown-storage-lab init|probe|hold|edit|inspect|compare ...")
		return exitUsage
	}
	fs := flag.NewFlagSet(args[0], flag.ContinueOnError)
	fs.SetOutput(out)
	scratch := fs.String("scratch", "", "init: new scratch directory")
	input := fs.String("input", "", "init: fixtures from experiments/qt-296/fixtures.py")
	cases := fs.String("cases", "", "init: comma-separated case names")
	appdata := fs.String("appdata", "", "a case directory inside the scratch directory")
	work := fs.String("work", "", "work directory inside the scratch directory")
	report := fs.String("out", "", "new JSON file inside the scratch directory")
	support := fs.String("support", "lab", "edit: lab (chains and routes) or default")
	dump := fs.String("dump", "", "inspect: Qt -dump-configs output to read the manifest of")
	ready := fs.String("ready", "", "hold: file written once the lock is held")
	release := fs.String("release", "", "hold: file whose appearance releases the lock")
	timeout := fs.Duration("timeout", 5*time.Minute, "hold: release the lock after this long")
	mode := fs.String("mode", "", "compare: unchanged or handover")
	before := fs.String("before", "", "compare: earlier report")
	after := fs.String("after", "", "compare: later report")
	editRep := fs.String("edit", "", "compare handover: the edit report")
	if err := fs.Parse(args[1:]); err != nil {
		return exitUsage
	}
	fail := func(code int, err error) int {
		fmt.Fprintf(out, "%s: %v\n", args[0], err)
		return code
	}

	if args[0] == "init" {
		if *scratch == "" || *input == "" {
			return fail(exitUsage, errors.New("-scratch and -input are required"))
		}
		if err := initScratch(*scratch, *input, strings.Split(*cases, ","), now()); err != nil {
			if errors.Is(err, errRefused) {
				return fail(exitRefused, err)
			}
			return fail(exitFail, err)
		}
		fmt.Fprintln(out, "init: ok")
		return exitOK
	}
	if args[0] == "compare" {
		return compareCmd(*mode, *before, *after, *editRep, *report, *appdata, *dump != "" || *mode == "handover", out, now)
	}

	config, err := labConfig(*appdata, now())
	if err != nil {
		return fail(exitRefused, err)
	}
	for _, p := range []string{*work, *report, *ready, *release} {
		if p != "" {
			if err := insideScratch(*appdata, p); err != nil {
				return fail(exitRefused, err)
			}
		}
	}
	switch args[0] {
	case "probe":
		// Exclusion from Go's side: Go must not get the lock while Qt runs.
		l, err := storage.Acquire(config, "crown-lab-probe")
		if errors.Is(err, storage.ErrBusy) {
			o, _ := storage.ReadOwner(config)
			fmt.Fprintf(out, "probe: busy, owner mode %q\n", o.Mode)
			return exitBusy
		}
		if err != nil {
			return fail(exitFail, err)
		}
		l.Release()
		fmt.Fprintln(out, "probe: free")
		return exitOK
	case "hold":
		if *ready == "" || *release == "" {
			return fail(exitUsage, errors.New("-ready and -release are required"))
		}
		s, err := storage.Open(config)
		if errors.Is(err, storage.ErrBusy) {
			return fail(exitBusy, err)
		}
		if err != nil {
			return fail(exitFail, err)
		}
		defer s.Close()
		if err := writeJSON(*ready, map[string]any{"pid": os.Getpid(), "mode": storage.LockMode}); err != nil {
			return fail(exitFail, err)
		}
		deadline := time.Now().Add(*timeout)
		for time.Now().Before(deadline) {
			if _, err := os.Stat(*release); err == nil {
				fmt.Fprintln(out, "hold: released")
				return exitOK
			}
			time.Sleep(100 * time.Millisecond)
		}
		return fail(exitFail, errors.New("timed out waiting for the release file"))
	case "edit":
		if *work == "" || *report == "" {
			return fail(exitUsage, errors.New("-work and -out are required"))
		}
		if err := os.Mkdir(*work, 0o700); err != nil {
			return fail(exitFail, err)
		}
		rep, err := edit(config, *work, *support)
		if werr := writeJSON(*report, rep); werr != nil && err == nil {
			err = werr
		}
		switch {
		case errors.Is(err, storage.ErrBlocked):
			fmt.Fprintf(out, "edit: blocked: %s\n", strings.Join(rep.Blocked, ", "))
			return exitBlocked
		case errors.Is(err, storage.ErrBusy):
			return fail(exitBusy, err)
		case err != nil:
			return fail(exitFail, err)
		}
		fmt.Fprintf(out, "edit: ok, renamed %d, added %d, return plan compatible %v\n", rep.Renamed, rep.Added, rep.ReturnPlanOK)
		return exitOK
	case "inspect":
		if *work == "" || *report == "" {
			return fail(exitUsage, errors.New("-work and -out are required"))
		}
		if *dump != "" {
			if err := insideScratch(*appdata, *dump); err != nil {
				return fail(exitRefused, err)
			}
		}
		if err := os.MkdirAll(*work, 0o700); err != nil {
			return fail(exitFail, err)
		}
		rep, err := inspect(config, *work, *dump)
		if err != nil {
			return fail(exitFail, err)
		}
		if err := writeJSON(*report, rep); err != nil {
			return fail(exitFail, err)
		}
		fmt.Fprintf(out, "inspect: owner %q, %d files\n", rep.LockOwner, len(rep.Files))
		return exitOK
	}
	return fail(exitUsage, fmt.Errorf("unknown command"))
}

func compareCmd(mode, beforePath, afterPath, editPath, outPath, appdata string, wantDump bool, out io.Writer, now func() time.Time) int {
	if _, err := labConfig(appdata, now()); err != nil {
		fmt.Fprintf(out, "compare: %v\n", err)
		return exitRefused
	}
	if outPath == "" || insideScratch(appdata, outPath) != nil {
		fmt.Fprintln(out, "compare: -out must be a new file inside the scratch directory")
		return exitUsage
	}
	var b, a Report
	if err := readJSON(beforePath, &b); err != nil {
		return failf(out, err)
	}
	if err := readJSON(afterPath, &a); err != nil {
		return failf(out, err)
	}
	var c checks
	switch mode {
	case "unchanged":
		c = compareUnchanged(&b, &a)
	case "handover":
		var e EditReport
		if err := readJSON(editPath, &e); err != nil {
			return failf(out, err)
		}
		c = compareHandover(&b, &a, &e, wantDump)
	default:
		fmt.Fprintln(out, "compare: -mode unchanged|handover")
		return exitUsage
	}
	if err := writeJSON(outPath, map[string]any{"mode": mode, "passed": c.passed(), "checks": c}); err != nil {
		return failf(out, err)
	}
	for _, x := range c {
		verdict := "PASS"
		if !x.OK {
			verdict = "FAIL"
		}
		fmt.Fprintf(out, "%s %s %s\n", verdict, x.Name, x.Note)
	}
	if !c.passed() {
		return exitFail
	}
	return exitOK
}

func readJSON(path string, v any) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	return json.Unmarshal(data, v)
}

func failf(out io.Writer, err error) int {
	fmt.Fprintf(out, "compare: %v\n", err)
	return exitFail
}
