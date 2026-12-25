package update

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"

	"ThroneCore/crown/update/route"
)

// Transfer downloads an offer obtained by the coordinator from Checker.
// The renderer can request a download but never supplies a URL or digest.
// Policy returns the currently available tunnel and whether a direct route
// is permitted. It is called again before every retry.
type Transfer struct {
	Source   Source
	Policy   func() (tunnel DialFunc, directAllowed bool)
	Progress func(received, total int64)
}

var ErrNoRoute = errors.New("no permitted update route")
var ErrIntegrity = errors.New("invalid release file size or SHA-256")

// ValidateSimpleArchive additionally requires an executable UI. The older
// Install/Recover contract must continue to recognize the original Qt
// installation, including when recovering a failed first upgrade.
func ValidateSimpleArchive(platform, filename string) error {
	layout, ok := installLayouts[platform]
	if !ok {
		return errors.New("unsupported archive platform")
	}
	reader, err := zip.OpenReader(filename)
	if err != nil {
		return err
	}
	defer reader.Close()
	entries, err := readArchive(&reader.Reader, layout)
	if err != nil {
		return err
	}
	prefix := ""
	if layout.bundle {
		prefix = "Contents/MacOS/"
	}
	for _, bin := range []string{"Crown", "CrownUI", "ThroneCore"} {
		found := false
		for _, entry := range entries {
			if entry.rel == path.Join(prefix, bin) && entry.kind == kindFile && entry.perm&0100 != 0 && entry.file.UncompressedSize64 > 0 {
				found = true
				break
			}
		}
		if !found {
			return fmt.Errorf("missing or non-executable %s", bin)
		}
	}
	return nil
}

// FetchSimple stores only a verified file in an application-private cache.
// It never runs an installer. A caller must bind the user's explicit
// installation decision to this exact offer and recheck the file at use.
func (t Transfer) FetchSimple(ctx context.Context, cache, platform string, offer Offer) (string, error) {
	name, ok := Assets[platform]
	if !ok || offer.File != name || offer.FileURL != t.Source.DownloadURL+offer.Version.Tag()+"/"+name ||
		offer.Size < 1 || offer.Size > MaxFileSize || !sha256Pattern.MatchString(offer.SHA256) {
		return "", errors.New("invalid release offer")
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	dir := filepath.Join(cache, offer.SHA256)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return "", err
	}
	st, err := os.Lstat(dir)
	if err != nil || !st.IsDir() {
		return "", errors.New("invalid update cache")
	}
	target := filepath.Join(dir, name)
	check := func(filename string) error {
		if platform == "windows-x64" {
			return nil
		}
		return ValidateSimpleArchive(platform, filename)
	}
	if err := VerifyCached(ctx, target, offer); err == nil {
		if err := check(target); err != nil {
			return "", err
		}
		return target, nil
	}
	if t.Policy == nil {
		return "", ErrNoRoute
	}
	var previous string
	var failure error
	for {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		dial, direct := t.Policy()
		// CanRetry already applies the shared HTTP status policy and
		// excludes TLS, integrity, local file and redirect errors.
		next := route.NextRoute(previous, "network", 0, dial != nil, direct, false)
		if next == "" {
			if failure != nil {
				return "", failure
			}
			return "", ErrNoRoute
		}
		if next == "direct" {
			dial = nil
		}
		tmp, err := t.attempt(ctx, dir, dial, offer)
		if err != nil {
			if ctx.Err() != nil {
				return "", ctx.Err()
			}
			if next != "tunnel" || !CanRetry(err) {
				return "", err
			}
			previous, failure = next, err
			continue
		}
		defer os.Remove(tmp)
		if err := check(tmp); err != nil {
			return "", err
		}
		if err := ctx.Err(); err != nil {
			return "", err
		}
		if err := os.Rename(tmp, target); err != nil {
			return "", err
		}
		return target, nil
	}
}

// VerifyCached streams the whole file again, including on a cache hit.
// No result from a previous check authorizes a replaced or truncated file.
func VerifyCached(ctx context.Context, filename string, offer Offer) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	info, err := os.Lstat(filename)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || offer.Size < 1 || offer.Size > MaxFileSize || info.Size() != offer.Size {
		return ErrIntegrity
	}
	f, err := os.Open(filename)
	if err != nil {
		return err
	}
	defer f.Close()
	return copyChecked(ctx, io.Discard, f, offer, nil)
}

func (t Transfer) attempt(ctx context.Context, dir string, dial DialFunc, offer Offer) (string, error) {
	client, closeClient := newClient(dial)
	defer closeClient()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, offer.FileURL, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", "Crown-updater")
	req.Header.Set("Accept-Encoding", "identity")
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", &statusError{address: offer.FileURL, code: resp.StatusCode}
	}
	if resp.ContentLength >= 0 && resp.ContentLength != offer.Size {
		return "", ErrIntegrity
	}
	f, err := os.CreateTemp(dir, ".download-")
	if err != nil {
		return "", err
	}
	err = copyChecked(ctx, f, resp.Body, offer, t.Progress)
	if err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err == nil {
		err = closeErr
	}
	if err != nil {
		_ = os.Remove(f.Name())
		return "", err
	}
	return f.Name(), nil
}

func copyChecked(ctx context.Context, dst io.Writer, src io.Reader, offer Offer, progress func(int64, int64)) error {
	digest := sha256.New()
	w := io.MultiWriter(dst, digest)
	buf := make([]byte, 64<<10)
	var received int64
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		n, err := src.Read(buf)
		if n > 0 {
			received += int64(n)
			if received > offer.Size {
				return ErrIntegrity
			}
			if _, writeErr := w.Write(buf[:n]); writeErr != nil {
				return writeErr
			}
			if progress != nil {
				progress(received, offer.Size)
			}
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if received != offer.Size || hex.EncodeToString(digest.Sum(nil)) != offer.SHA256 {
		return ErrIntegrity
	}
	return nil
}
