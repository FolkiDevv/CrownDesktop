package desktop

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"os"
	"path/filepath"
)

// RunLibraryWithQtCopy offers a confirmed copy only to a first-run owner.
// A secondary launch sends only SHOW. The dialog never receives the path.
func RunLibraryWithQtCopy(ctx context.Context, config string) error {
	return runLibrary(ctx, "SHOW", false, nil, newQtCopyOffer(config))
}

func newQtCopyOffer(config string) *qtCopyOffer {
	return &qtCopyOffer{config: config, confirm: confirmQtCopyDialog}
}

func confirmQtCopyDialog(ctx context.Context, language string) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	exe, err := os.Executable()
	if err != nil {
		return false, errUI
	}
	u, err := launchRenderer(filepath.Dir(exe), nil, false, language, "--qt-wizard")
	if err != nil {
		return false, errUI
	}
	go u.read(frameLimit, frame)
	return serveQtCopyDialog(ctx, u.frames, u.send, func() int {
		u.close() // Send EOF and wait for the renderer before reading exitCode.
		return u.exitCode
	})
}

func serveQtCopyDialog(
	ctx context.Context, frames <-chan string, send func(...string) bool, closeUI func() int,
) (confirmed bool, err error) {
	defer func() {
		code := closeUI()
		if ctxErr := ctx.Err(); ctxErr != nil {
			confirmed, err = false, ctxErr
		} else if code != 0 {
			confirmed, err = false, errUI
		}
	}()
	if err := ctx.Err(); err != nil {
		return false, err
	}
	var nonce [16]byte
	rand.Read(nonce[:])
	token := hex.EncodeToString(nonce[:])
	if !send("WIZARD 1 " + token + " copy-profile") {
		return false, errUI
	}
	select {
	case <-ctx.Done():
		return false, ctx.Err()
	case reply, ok := <-frames:
		if !ok {
			return false, errUI
		}
		switch reply {
		case "CHOOSE 1 " + token + " copy":
			return true, nil
		case "CHOOSE 1 " + token + " exit":
			return false, nil
		default:
			return false, errUI
		}
	}
}
