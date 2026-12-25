"""Generate a temporary Go build overlay for the stand VM. No source tree edits."""

import argparse
import json
from pathlib import Path


def overlay(dest):
    dest.mkdir(parents=True, exist_ok=False)
    replace = {}
    core = Path(__file__).resolve().parents[2] / "core"
    hooks = [
        ("crown/api/start.go", "func PrepareStart(", "request", "prepare"),
        ("internal/rpc/lifecycle.go", "func (s *server) Start(", "in", "start"),
    ]
    for path, anchor, param, label in hooks:
        original = core / path
        code = original.read_text(encoding="utf-8")
        if code.count(anchor) != 1:
            raise ValueError(f"review hook in {path}")
        pos = code.index("\n", code.index(anchor))
        # A separate, explicitly enabled stand build. Never point it at user data.
        hook = '''
    if dir := os.Getenv("CROWN_QT296_STAND"); dir != "" {
        if payload, err := json.Marshal(PARAM); err == nil {
            if file, err := os.CreateTemp(dir, "LABEL-*.json"); err == nil {
                file.Write(payload)
                file.Close()
            }
        }
    }'''.replace("PARAM", param).replace("LABEL", label)
        if label == "start":
            # Keep Start in flight long enough for a deterministic UI cancellation.
            hook += '''
    if os.Getenv("CROWN_QT296_DELAY") == "1" {
        time.Sleep(6 * time.Second)
    }'''
        code = code[:pos] + hook + code[pos:]
        code = code.replace('import (', 'import (\n    "os"\n    "encoding/json"', 1)
        output = dest / original.name
        output.write_text(code, encoding="utf-8")
        replace[str(original)] = str(output.resolve())
    (dest / "probe.json").write_text(json.dumps({"Replace": replace}), encoding="utf-8")


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("new_directory", type=Path)
    overlay(parser.parse_args().new_directory)
