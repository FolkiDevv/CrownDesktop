package main

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func qtConfigArgument() string {
	if runtime.GOOS == "windows" {
		return `D:\private Профиль 中文\config`
	}
	return "/private Профиль 中文/config"
}

func TestQtCopyDispatch(t *testing.T) {
	ctx := t.Context()
	path := qtConfigArgument()
	for _, tc := range []struct {
		err  error
		code int
	}{
		{nil, 0},
		{context.Canceled, 0},
		{fmt.Errorf("%s: %w", path, context.Canceled), 0},
		{errors.New(path), 1},
		{context.DeadlineExceeded, 1},
	} {
		calls := 0
		run := func(c context.Context, config string) error {
			calls++
			if c != ctx || config != path {
				t.Fatal("changed context or Unicode path")
			}
			return tc.err
		}
		status, code, handled := dispatchQtCopy(ctx, []string{"--qt-copy", path}, false, "off", run)
		if !handled || calls != 1 || code != tc.code || (status == "") != (code == 0) || strings.Contains(status, "private") {
			t.Fatalf("unexpected copy result: handled=%v calls=%d code=%d", handled, calls, code)
		}
	}
}

func TestQtCopyRejectsBeforeOwner(t *testing.T) {
	reject := func(vm bool, headless string, args ...string) {
		t.Helper()
		status, code, handled := dispatchQtCopy(t.Context(), args, vm, headless, func(context.Context, string) error {
			t.Fatal("invalid command reached owner")
			return nil
		})
		if !handled || code != 2 || status == "" || strings.Contains(status, "private") {
			t.Fatal("unsafe or missing usage error")
		}
	}
	const flag = "--qt-copy"
	path := qtConfigArgument()
	reject(true, "", flag, path)
	reject(false, "yes", flag, path)
	reject(false, "", flag)
	reject(false, "", flag+"="+path)
	reject(false, "", path, flag)
	for _, extra := range []string{
		"-tray", "-quit", "-wait_pid=42", "--quit-owner", "--restore-library-proxy", "--help",
		"--qt-check", "--qt-select", "--qt-return", flag, "crown://addsub?url=private",
	} {
		reject(false, "", extra, flag, path)
		reject(false, "", flag, path, extra)
		reject(false, "", flag, extra)
	}
	sep := string(filepath.Separator)
	for _, invalid := range []string{
		"", "config", "private/config", `C:private\config`, `\\server\private\config`, "//server/private/config",
		`\\?\C:\private\config`, `\\.\C:\private\config`, "file:///private/config",
		filepath.Dir(path), path + sep, path + sep + "crown.db",
	} {
		reject(false, "", flag, invalid)
	}
	for _, part := range []string{"", ".", "..", "a" + sep + "..", "a?", "a\x00", "a\n", "a\xff"} {
		reject(false, "", flag, filepath.Dir(path)+sep+part+sep+"config")
	}
	if runtime.GOOS == "windows" {
		for _, invalid := range []string{
			`1:\private\config`, `C:/private/config`, `C:\private.\config`, `C:\private \config`,
			`C:\private:stream\config`, `C:\NUL\config`, `C:\private*\config`,
		} {
			reject(false, "", flag, invalid)
		}
	}
}

func TestQtCopyLeavesOtherLaunchesAlone(t *testing.T) {
	for _, args := range [][]string{
		nil, {"-tray"}, {"-quit"}, {"--help"}, {"-wait_pid=42"}, {"--quit-owner", "42"},
		{"--restore-library-proxy"}, {"crown://addsub?url=https%3A%2F%2Fexample.invalid%2F--qt-copy"},
		{"--qt-check"}, {"--qt-select", "1", "2"}, {"--qt-return", "copy.thrn"},
	} {
		for _, vm := range []bool{false, true} {
			status, code, handled := dispatchQtCopy(t.Context(), args, vm, "", func(context.Context, string) error {
				t.Fatal("unexpected offer")
				return nil
			})
			if handled || code != 0 || status != "" {
				t.Fatal("intercepted unrelated launch")
			}
		}
	}
}
