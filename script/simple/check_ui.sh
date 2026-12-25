#!/bin/bash
# Crown: the source checks of CrownUI (desktop/ui), as its README lists them: the pinned Rust, formatting, clippy
# without warnings and the tests, which also check the types build.rs generates from schema/ui-protocol.schema.json
# against schema/examples. Always from desktop/ui: rust-toolchain.toml and .cargo/config.toml apply there only.
#
#   script/simple/check_ui.sh    from the repository root
set -euo pipefail

[ -f desktop/ui/Cargo.toml ] || { echo "::error::run from the repository root" >&2; exit 1; }
cd desktop/ui
want="rustc $(tr -d '\r' < rust-toolchain.toml | sed -n 's/^channel = "\(.*\)"$/\1/p')"
rust="$(rustc --version)"
case "$rust" in
    "$want "*) ;;
    *) echo "::error::desktop/ui wants $want, rustup gives $rust" >&2; exit 1 ;;
esac
# The schema and its examples are the contract with Go: each must parse, and each example line fit the line limit.
node -e '
const fs = require("fs");
const schema = JSON.parse(fs.readFileSync("schema/ui-protocol.schema.json", "utf8"));
const max = schema["x-crown"].maxLineBytes;
// invalid-states.jsonl breaks the rules on purpose: cargo test checks that CrownUI refuses each line.
for (const f of ["commands.jsonl", "states.jsonl"]) {
  const text = fs.readFileSync("schema/examples/" + f);
  if (text[0] === 0xef) throw new Error(f + ": BOM");
  if (text.includes(13)) throw new Error(f + ": CR");
  text.toString("utf8").split("\n").filter(Boolean).forEach((line, i) => {
    if (Buffer.byteLength(line) + 1 > max) throw new Error(f + ":" + (i + 1) + ": longer than " + max);
    JSON.parse(line);
  });
}
' || { echo "::error::desktop/ui/schema: the contract files are malformed" >&2; exit 1; }
cargo fmt --check
cargo clippy --locked --all-targets -- -D warnings
cargo test --locked
echo "CrownUI: $rust, fmt, clippy and tests passed"
