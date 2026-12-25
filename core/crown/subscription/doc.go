// Package subscription is the Go side of import, subscriptions and the server list (#301, epic #294).
//
// It ports what the Qt client does in src/configs/sub (parser, updater, reconcile) and src/crown/import,
// src/crown/subscriptions (import plan, links, notices), with the parts kept apart:
//
//   - reading: [Classify] turns text from any source (typed text, QR, file, drag, an external link) into a [Plan]
//     without a request or a write; [Preview] checks one subscription URL and gives the host to show;
//     [ParseBody] turns a subscription body into [Entry] values;
//   - loading: [Fetcher] makes the HTTP request under the redirect, header, size and proxy rules;
//   - writing: [Reconcile] and [Decide] say what an update changes, [Updater] applies it through a [Store];
//   - timing: [Scheduler] runs background updates.
//
// Everything that comes in (links, files, the clipboard, QR codes, answers of a server) is untrusted. Error texts and
// String methods never carry a subscription URL, its token or a server password: logs may print them.
//
// [FetchTest] is the narrow entry point of the first Go + Rust path (#300): it reads one subscription from a local stand
// on a loopback address and returns its first usable Shadowsocks server.
package subscription
