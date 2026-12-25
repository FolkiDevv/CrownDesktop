// Package launchplan turns a profile and the settings into a launch plan: the sing-box configuration the core
// checks (CheckConfig) and then starts (Start). It replaces the generators of src/configs step by step (#302), as the
// compatibility matrix of #295 allows (docs/design/migration/scope-protocols.md).
//
// The package is portable: it imports the standard library only, so the shared core, core/mobile and the desktop
// coordinator can all use it without the desktop RPC code. TUN and the settings of one OS come from the adapter of
// that platform, not from here.
//
// Rules that hold for every plan:
//   - a listener is on the loopback address only;
//   - the selected server is the only way out: a plan has no direct or block outbound to fall back on;
//   - a type that is not ported yet, or that the matrix refuses, fails with an Error and never becomes another type;
//   - nothing from the input starts a program.
package launchplan
