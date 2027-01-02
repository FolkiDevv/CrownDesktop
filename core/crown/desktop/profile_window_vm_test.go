//go:build crown_vm

package desktop

import (
	"bytes"
	"context"
	"database/sql"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"testing"
)

// The verified catalog is read-only. Save to a private fixture owned by Go.
// The guest driver exercises the same RunProfileWindow that a data owner
// would call. There are no test commands or process hooks in the coordinator.
func checkProfileWindow(t *testing.T, ctx context.Context, root string, db *sql.DB, crown []byte, probe ProfileProbe, port uint16) {
	t.Helper()
	path := filepath.Join(root, "selection.json")
	if err := os.WriteFile(path, crown, 0600); err != nil {
		t.Fatal(err)
	}
	src := ProfileSource{
		DB:       db,
		Settings: func(context.Context) ([]byte, error) { return os.ReadFile(path) },
		Replace: func(ctx context.Context, old, next []byte) error {
			current, err := os.ReadFile(path)
			if err != nil || !bytes.Equal(old, current) {
				return errProfileData
			}
			if err := os.WriteFile(path+".tmp", next, 0600); err != nil {
				return err
			}
			if err := ctx.Err(); err != nil {
				return err
			}
			return os.Rename(path+".tmp", path)
		},
		Probe: probe,
	}
	t.Logf("window fixture ready port=%d", port)
	for i := 1; i <= 2; i++ {
		if err := RunProfileWindow(ctx, "SHOW", src); err != nil {
			t.Fatal("window", i, err)
		}
		if err := ctx.Err(); err != nil {
			t.Fatal(err)
		}
		ln, err := net.Listen("tcp4", fmt.Sprintf("127.0.0.1:%d", port))
		if err != nil {
			t.Fatal("window exit left the listener open")
		}
		ln.Close()
		saved, err := src.load(ctx, nil)
		if err != nil {
			t.Fatal("reopen", err)
		}
		t.Logf("window=%d saved=%d port-free", i, saved.view.Selection.Stored.Server)
	}
}
