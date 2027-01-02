package desktop

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"ThroneCore/crown/desktop/storage"
)

func TestChooseLibraryReopensCopy(t *testing.T) {
	ctx := t.Context()
	c, root := qtCopyFixture(t, "4")
	before := qtCopyInputs(t, c)
	calls := 0
	offer := &qtCopyOffer{config: c.dir, confirm: func(_ context.Context, language string) (bool, error) {
		calls++
		return language == "ru", nil
	}}
	src, err := chooseLibrarySource(ctx, root, false, offer)
	qtClientOK(t, err)
	defer src.DB.Close()
	p, err := readInterfaceSettings(ctx, src.DB)
	qtClientOK(t, err)
	next := p
	next.Language = "en"
	if calls != 1 || p.Language != "ru" || !writeInterface(ctx, src.DB, p, next) {
		t.Fatal("expected one confirmation and an editable local language")
	}
	qtClientOK(t, src.DB.Close())
	if !reflect.DeepEqual(before, qtCopyInputs(t, c)) {
		t.Fatal("changed the original profile")
	}
	qtClientOK(t, os.Rename(c.dir, c.dir+"-offline"))
	for _, candidate := range []*qtCopyOffer{offer, nil} {
		again, err := chooseLibrarySource(ctx, root, false, candidate)
		qtClientOK(t, err)
		got, err := readInterfaceSettings(ctx, again.DB)
		qtClientOK(t, again.DB.Close())
		qtClientOK(t, err)
		if calls != 1 || got != next || again.systemDir != root || again.library.firstWelcome {
			t.Fatal("restart repeated import or lost private settings")
		}
	}
}

func TestChooseLibraryNoFallback(t *testing.T) {
	for _, tc := range []struct {
		name  string
		want  error
		calls int
	}{
		{"decline", context.Canceled, 1},
		{"cancel", context.Canceled, 1},
		{"failed", errUI, 1},
		{"blocked", storage.ErrBlocked, 0},
		{"changed", storage.ErrConflict, 1},
		{"missing-confirmation", storage.ErrBlocked, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			c, root := qtCopyFixture(t, "4")
			if tc.name == "blocked" {
				qtClientWrite(t, c.dir, "crown.json", []byte("{"))
			}
			calls := 0
			before := qtCopyInputs(t, c)
			offer := &qtCopyOffer{config: c.dir, confirm: func(context.Context, string) (bool, error) {
				calls++
				switch tc.name {
				case "decline":
					return false, nil
				case "cancel":
					cancel()
				case "failed":
					return true, errUI
				case "changed":
					// Approval must bind the exact preflight inputs, even if a
					// second preflight would also approve the new settings.
					qtClientWrite(t, c.dir, "crown.json", []byte(qtClientPrefs+" "))
					before["crown.json"] = []byte(qtClientPrefs + " ")
				}
				return true, nil
			}}
			if tc.name == "missing-confirmation" {
				offer.confirm = nil
			}
			src, err := chooseLibrarySource(ctx, root, false, offer)
			if !errors.Is(err, tc.want) || src.DB != nil || calls != tc.calls {
				t.Fatalf("unexpected result %v after %d confirmations", err, calls)
			}
			entries, err := os.ReadDir(filepath.Dir(root))
			qtClientOK(t, err)
			if len(entries) != 0 || !reflect.DeepEqual(before, qtCopyInputs(t, c)) {
				t.Fatal("left a library or modified the profile")
			}
		})
	}
}

func TestChooseLibraryConflict(t *testing.T) {
	ctx := t.Context()
	c, root := qtCopyFixture(t, "1")
	offer := &qtCopyOffer{config: c.dir, confirm: func(context.Context, string) (bool, error) {
		t.Fatal("existing directory prompted for import")
		return false, nil
	}}
	src, err := chooseLibrarySource(ctx, root, false, nil)
	qtClientOK(t, err)
	qtClientOK(t, src.DB.Close())
	again, err := chooseLibrarySource(ctx, root, false, offer)
	qtClientOK(t, err)
	qtClientOK(t, again.DB.Close())
	if !src.library.firstWelcome || again.library.firstWelcome {
		t.Fatal("standalone library was not reopened")
	}
	other := root + "-copy"
	copySrc, err := createQtCopy(ctx, other, confirmQtCopy(t, c, other, storage.DefaultSupport()))
	qtClientOK(t, err)
	qtClientOK(t, copySrc.DB.Close())
	qtClientOK(t, os.Rename(filepath.Join(other, qtCopyDB), filepath.Join(root, qtCopyDB)))
	for path, want := range map[string]error{root: storage.ErrConflict, other: errProfileData} {
		dir := qtClientCase{dir: path}
		before := dir.files(t)
		src, err := chooseLibrarySource(ctx, path, false, offer)
		if err != want || src.DB != nil || !reflect.DeepEqual(before, dir.files(t)) {
			t.Fatal("opened or changed a conflicting or incomplete library", err)
		}
	}
}
