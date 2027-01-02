package desktop

import (
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"ThroneCore/crown/desktop/storage"
)

func TestQtDialogLanguage(t *testing.T) {
	for _, tc := range []struct {
		name, qt, parent, want string
	}{
		{"russian", "4", "en", "ru"},
		{"automatic", "0", "en", ""},
		{"english", "1", "ru", "en"},
		{"unknown", "2", "en", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root, c := transitionFixture(t)
			t.Setenv("CROWN_UI_LANG", tc.parent)
			qtClientSQL(t, c.dir, "INSERT INTO settings VALUES ('language','"+tc.qt+"')")
			before := c.files(t)
			w := qtWizard{}
			if phase := w.inspect(root); phase != "intro" || w.lang != tc.want {
				t.Fatalf("wizard phase %q, language %q, want intro and %q", phase, w.lang, tc.want)
			}
			if !reflect.DeepEqual(before, c.files(t)) {
				t.Fatal("wizard inspection changed the Qt profile")
			}

			q, err := w.scope.acquire(t.Context(), true)
			qtClientOK(t, err)
			defer func() { qtClientOK(t, q.session.Close()) }()
			qtClientOK(t, storage.RequireHeld(q.session.Lock, c.dir))
			before = c.files(t)
			if got := q.dialogLanguage(); got != tc.want {
				t.Fatalf("return dialog language = %q, want %q", got, tc.want)
			}
			qtClientOK(t, storage.RequireHeld(q.session.Lock, c.dir))
			if !reflect.DeepEqual(before, c.files(t)) {
				t.Fatal("return dialog language lookup changed the Qt profile")
			}
			qtClientCheckDB(t, filepath.Join(c.dir, "crown.db"), "SELECT value='"+tc.qt+"' FROM settings WHERE key='language'")
			if got := os.Getenv("CROWN_UI_LANG"); got != tc.parent {
				t.Fatalf("parent language = %q, want %q", got, tc.parent)
			}
		})
	}
}

func TestRendererEnvironmentWithLanguage(t *testing.T) {
	for _, tc := range []struct {
		name, lang, parent, want string
	}{
		{"russian", "ru", "en", "ru"},
		{"automatic", "", "en", "en"},
		{"english", "en", "ru", "en"},
		{"unknown", "fr", "ru", "ru"},
		{"invalid-both", "fr", "de", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("CROWN_UI_LANG", tc.parent)
			env := []string{"CROWN_UI_LANG=ru", "crown_ui_lang=en", "CROWN_UI_LANG=fr"}
			var got, want []string
			for _, entry := range rendererEnvironmentWithLanguage(env, tc.lang) {
				key, _, _ := strings.Cut(entry, "=")
				if strings.EqualFold(key, "CROWN_UI_LANG") {
					got = append(got, entry)
				}
			}
			if tc.want != "" {
				want = []string{"CROWN_UI_LANG=" + tc.want}
			}
			if !slices.Equal(got, want) {
				t.Fatalf("renderer language entries = %q, want %q", got, want)
			}
			if parent := os.Getenv("CROWN_UI_LANG"); parent != tc.parent {
				t.Fatalf("parent language = %q, want %q", parent, tc.parent)
			}
		})
	}
}
