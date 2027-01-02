package game

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// runner.ini uses QSettings' [runner] group, including the comma-separated
// QStringList format. Never fall back to the process working directory.
type preferences struct {
	path             string
	best, volume     int
	visits           []int
	muted, introSeen bool
}

func load(dir string) preferences {
	p := preferences{volume: 40}
	if !filepath.IsAbs(dir) {
		return p
	}
	p.path = filepath.Join(dir, "runner.ini")
	info, err := os.Lstat(p.path)
	if errors.Is(err, os.ErrNotExist) {
		return p
	}
	if err != nil || !info.Mode().IsRegular() || info.Size() > 65536 {
		p.path = ""
		return p
	}
	f, err := os.Open(p.path)
	if err != nil {
		p.path = ""
		return p
	}
	defer f.Close()
	lines := bufio.NewScanner(io.LimitReader(f, 65536))
	group := false
	for lines.Scan() {
		line := strings.TrimSpace(strings.TrimPrefix(lines.Text(), "\ufeff"))
		if strings.HasPrefix(line, "[") {
			group = line == "[runner]"
			continue
		}
		if !group {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		v = strings.TrimSpace(v)
		switch strings.TrimSpace(k) {
		case "best":
			if n, err := strconv.ParseInt(v, 10, 32); err == nil {
				p.best = max(0, int(n))
			}
		case "volume":
			if n, err := strconv.Atoi(v); err == nil {
				p.volume = min(100, max(1, n))
			}
		case "muted":
			p.muted = strings.EqualFold(v, "true") || v == "1"
		case "introSeen":
			p.introSeen = strings.EqualFold(v, "true") || v == "1"
		case "visits":
			for _, id := range strings.Split(v, ",") {
				if n, err := strconv.Atoi(strings.Trim(strings.TrimSpace(id), "\"")); err == nil {
					p.visits = append(p.visits, n)
				}
			}
		}
	}
	if lines.Err() != nil {
		p.path = ""
	}
	p.visits = newAlbum(p.visits).Visits
	return p
}

func (p preferences) save() error {
	if p.path == "" {
		return os.ErrInvalid
	}
	f, err := os.CreateTemp(filepath.Dir(p.path), ".runner-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	var ids []string
	for _, id := range p.visits {
		ids = append(ids, strconv.Itoa(id))
	}
	_, err = fmt.Fprintf(f, "[runner]\nbest=%d\nintroSeen=%t\nmuted=%t\nvisits=%s\nvolume=%d\n", p.best, p.introSeen, p.muted, strings.Join(ids, ", "), p.volume)
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(f.Name(), p.path)
}
