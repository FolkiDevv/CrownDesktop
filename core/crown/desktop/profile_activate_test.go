package desktop

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"
	"time"
)

const (
	catalogHelloOld      = `{"id":1,"action":"hello","version":4}`
	catalogHelloActivate = `{"id":1,"action":"hello","version":4,"activate":true}`
)

func TestProfileActivateHello(t *testing.T) {
	for _, line := range []string{catalogHelloOld, catalogHelloActivate} {
		cmd, err := profileCommand(line, 0, 0, true)
		if err != nil || cmd.Version != 4 || cmd.activate != (line == catalogHelloActivate) {
			t.Fatalf("hello %s: %v", line, err)
		}
	}
	for _, extra := range []string{
		`"activate":false`, `"activate":null`, `"activate":1`, `"activate":"true"`, `"Activate":true`,
		`"activate":true,"activate":true`, `"activate":true,"extra":1`,
	} {
		line := strings.TrimSuffix(catalogHelloOld, "}") + "," + extra + "}"
		if _, err := profileCommand(line, 0, 0, true); err == nil {
			t.Errorf("accepted %s", line)
		}
	}
	for _, version := range []int{1, 2} {
		line := fmt.Sprintf(`{"id":1,"action":"hello","version":%d`, version)
		if cmd, err := profileCommand(line+"}", 0, 0, false); err != nil || cmd.activate {
			t.Errorf("legacy hello v%d: %v", version, err)
		}
		if _, err := profileCommand(line+`,"activate":true}`, 0, 0, false); err == nil {
			t.Errorf("activation on v%d", version)
		}
	}
	if _, err := profileCommand(catalogHelloActivate+"{}", 0, 0, true); err == nil {
		t.Error("accepted a second JSON value")
	}
	if _, err := profileCommand(`{"id":2,"action":"show","activate":true}`, 1, 4, true); err == nil {
		t.Error("accepted late opt-in")
	}
}

func TestProfileActivateEnvironment(t *testing.T) {
	const stream = "--catalog-stream"
	for _, tc := range []struct {
		args []string
		want []string
	}{
		{[]string{stream}, []string{"CROWN_UI_ACTIVATE=1"}},
		{nil, nil},
		{[]string{"--simple"}, nil},
		{[]string{stream, stream}, nil},
		{[]string{stream, "--welcome-guard"}, nil},
		{[]string{stream + "=1"}, nil},
	} {
		for _, guard := range []*os.File{nil, new(os.File)} {
			env := []string{"CROWN_UI_ACTIVATE=0", "Crown_UI_Activate=1", "crown_ui_activate=other", "KEEP=yes"}
			cmd := &exec.Cmd{Env: rendererEnvironmentWithLanguage(env, "ru", tc.args...)}
			configureRenderer(cmd, guard, false, tc.args)
			var got []string
			for _, entry := range cmd.Env {
				if key, _, _ := strings.Cut(entry, "="); strings.EqualFold(key, "CROWN_UI_ACTIVATE") {
					got = append(got, entry)
				}
			}
			if !slices.Equal(got, tc.want) || !slices.Contains(cmd.Env, "KEEP=yes") {
				t.Errorf("args %q guard %t: got %q", tc.args, guard != nil, got)
			}
		}
	}
}

// Exercise serve with anonymous pipes and synthetic rows only. A second SHOW
// arrives after the first part, before the reader drains the catalog.
func TestProfileActivateDelivery(t *testing.T) {
	for _, hello := range []string{catalogHelloOld, catalogHelloActivate} {
		t.Run(hello, func(t *testing.T) {
			optedIn := hello == catalogHelloActivate
			w := new(profileWindow)
			w.source.library = new(profileLibrary)
			w.source.library.options.AllowURL = func(string) bool { return true }
			const rows = 1002
			w.list.rows = sampleRows(rows)
			w.idle()
			updates := make(chan profileSample)
			w.updates = updates
			choice := make(chan choiceResult)
			if optedIn {
				w.choiceDone, w.cancelChoice = choice, func() {}
			}
			pipe := func() (*os.File, *os.File) {
				t.Helper()
				r, wr, err := os.Pipe()
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { r.Close(); wr.Close() })
				return r, wr
			}
			_, revoke := pipe()
			guard := &welcomeGuard{writer: revoke}
			w.welcome.guard = guard
			in, commands := pipe()
			out, writer := pipe()
			exited := make(chan struct{})
			close(exited)
			u := &ui{child: &child{done: exited}, input: in, output: writer, frames: make(chan string, 8), closed: make(chan struct{})}
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			actions := make(chan activation)
			done := make(chan bool, 1)
			go func() { done <- w.serve(ctx, u, actions, nil, 0); close(done) }()
			defer func() {
				out.Close()
				commands.Close()
				<-done
				cancel()
			}()
			action := func(name string) {
				t.Helper()
				a := activation{action: name, ack: make(chan struct{})}
				select {
				case actions <- a:
				case <-ctx.Done():
					t.Fatal("blocked activation", name)
				}
				select {
				case <-a.ack:
				case <-ctx.Done():
					t.Fatal("missing acknowledgement", name)
				}
			}
			reader := bufio.NewReaderSize(out, jsonLimit)
			read := func() string {
				t.Helper()
				line, err := readJSON(reader)
				if err != nil {
					t.Fatal(err)
				}
				return line
			}
			var revision uint64
			commit := func(show bool) profilePacket {
				t.Helper()
				revision++
				var p profilePacket
				if json.Unmarshal([]byte(read()), &p) != nil || p.State == nil || !p.State.Visible ||
					p.Revision != revision || p.State.Revision != revision {
					t.Fatalf("expected visible commit %d", revision)
				}
				if show && optedIn && read() != fmt.Sprintf(`{"activate":%d}`, revision) {
					t.Fatalf("wrong activation after commit %d", revision)
				}
				return p
			}

			action("SHOW")
			if !guard.closed.Load() {
				t.Fatal("SHOW left automatic clipboard access open")
			}
			if _, err := fmt.Fprintln(commands, hello); err != nil {
				t.Fatal(err)
			}
			for offset := 0; offset < rows; offset += profilePartRows {
				var p profilePacket
				if json.Unmarshal([]byte(read()), &p) != nil || p.Offset == nil || *p.Offset != offset || p.Revision != 1 || p.State != nil {
					t.Fatal("interrupted catalog at row", offset)
				}
				if offset == 0 {
					action("SHOW")
				}
			}
			commit(true)
			commit(true)
			if optedIn {
				select {
				case choice <- choiceResult{err: errProfileData}:
				case <-ctx.Done():
					t.Fatal("choice completion blocked")
				}
				commit(false)
			}
			action("TRAY")
			commit(false)
			action("crown://addsub?url=https://example.test/plan")
			before := commit(false)
			action("SHOW")
			after := commit(true)
			if before.Inbox == nil || before.Inbox.Question == 0 || after.Inbox == nil ||
				after.Inbox.Question != before.Inbox.Question || before.State.Pending == "" || after.State.Pending != before.State.Pending {
				t.Fatal("SHOW replaced the pending import")
			}
			select {
			case updates <- profileSample{seconds: 1}:
			case <-ctx.Done():
				t.Fatal("background update blocked")
			}
			commit(false)
			if _, err := fmt.Fprintln(commands, `{"id":2,"action":"quit"}`); err != nil {
				t.Fatal(err)
			}
			if rest, err := io.ReadAll(reader); err != nil || len(rest) != 0 || <-done || ctx.Err() != nil {
				t.Fatal("unexpected trailing delivery or restart")
			}
		})
	}
}
