package main

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"ThroneCore/crown/desktop/storage"
)

func TestTransitionDispatch(t *testing.T) {
	for _, tc := range []struct {
		args     []string
		action   string
		from, to int64
		name     string
		handover bool
		want     string
	}{
		{[]string{"--qt-check"}, "check", 0, 0, "", false, "checked"},
		{[]string{"--qt-select", "41", "602"}, "select", 41, 602, "", false, "selected"},
		{[]string{"--qt-select", "2147483647", "1"}, "select", 2147483647, 1, "", false, "selected"},
		{[]string{"--qt-return", "снимок_42.thrn"}, "return", 0, 0, "снимок_42.thrn", false, "kept"},
		{[]string{"--qt-return", "copy.thrn"}, "return", 0, 0, "copy.thrn", true, "handover"},
	} {
		t.Run(tc.want, func(t *testing.T) {
			ctx := t.Context()
			calls := 0
			got, code := transition(ctx, true, tc.args, func(c context.Context, action string, from, to int64, name string) (bool, error) {
				calls++
				if c != ctx || action != tc.action || from != tc.from || to != tc.to || name != tc.name {
					t.Fatal("wrong owner request")
				}
				return tc.handover, nil
			})
			if code != 0 || got != tc.want || calls != 1 {
				t.Fatalf("got %q, code %d, calls %d", got, code, calls)
			}
		})
	}
}

func TestTransitionRejectsBeforeOwner(t *testing.T) {
	reject := func(vm bool, args ...string) {
		t.Helper()
		got, code := transition(t.Context(), vm, args, func(context.Context, string, int64, int64, string) (bool, error) {
			t.Fatal("invalid command reached owner")
			return false, nil
		})
		if code != 2 || got == "" || strings.Contains(got, "private") {
			t.Fatal("invalid usage response")
		}
	}
	reject(false, "--qt-check")
	reject(false, "--qt-select", "41", "602")
	reject(false, "--qt-return", "private.thrn")
	reject(true)
	reject(true, "--qt-check", "extra")
	reject(true, "--qt-select")
	reject(true, "--qt-select", "41", "41")
	reject(true, "--qt-select", "41", "602", "--qt-check")
	reject(true, "--qt-return")
	reject(true, "--qt-return", "copy.thrn", "--qt-select")
	reject(true, "--qt-return=private.thrn")
	reject(true, "--qt-restore")
	for _, id := range []string{"", "0", "01", "-1", "+2", "2 ", "٢", "1.5", "2147483648", "18446744073709551616"} {
		reject(true, "--qt-select", id, "602")
		reject(true, "--qt-select", "41", id)
	}
	for _, name := range []string{"", "private", "../private.thrn", "C:\\private.thrn", "private.thrn:stream", "/private.thrn", "private\n.thrn", "private\x00.thrn", ".thrn", "private.thrn/other.thrn"} {
		reject(true, "--qt-return", name)
	}
}

func TestTransitionErrors(t *testing.T) {
	seen := map[string]bool{}
	for _, cause := range []error{storage.ErrBusy, storage.ErrBlocked, errors.New("private.db")} {
		got, code := transition(t.Context(), true, []string{"--qt-return", "private.thrn"}, func(context.Context, string, int64, int64, string) (bool, error) {
			return true, fmt.Errorf("private: %w", cause)
		})
		if code != 1 || got == "" || got == "handover" || strings.Contains(got, "private") || seen[got] {
			t.Fatalf("unsafe or ambiguous error %q, code %d", got, code)
		}
		seen[got] = true
	}
}
