//! Standalone reference consumer for the two inherited pipes. No renderer,
//! database, activation endpoint, credentials or core RPC in this process.
use std::{
    io::{self, BufRead, Read, Write},
    sync::mpsc::{sync_channel, Receiver},
    thread,
    time::Duration,
};

const LIMIT: u64 = 512;
type Result<T> = std::result::Result<T, ()>;

fn frame(reader: &mut impl BufRead) -> Result<String> {
    let mut line = Vec::new();
    reader
        .take(LIMIT)
        .read_until(b'\n', &mut line)
        .map_err(|_| ())?;
    if line.pop() != Some(b'\n') || line.is_empty() || !line.iter().all(|c| (32..=126).contains(c))
    {
        return Err(());
    }
    String::from_utf8(line).map_err(|_| ())
}

fn send(line: &str) -> Result<()> {
    let mut out = io::stdout().lock();
    writeln!(out, "{line}")
        .and_then(|_| out.flush())
        .map_err(|_| ())
}

#[derive(Default)]
struct View {
    session: String,
    revision: u64,
    core_ready: bool,
    resync: Option<u64>,
    last_id: u64,
}

impl View {
    // Events must be contiguous. Suppress stale status until a correlated
    // snapshot arrives, even if a later event looks valid.
    fn apply(&mut self, line: &str) -> Result<Option<String>> {
        let parts: Vec<_> = line.split(' ').collect();
        let [kind, id, session, revision, ready, visible, links] = parts.as_slice() else {
            return Err(());
        };
        let id: u64 = id.parse().map_err(|_| ())?;
        let revision: u64 = revision.parse().map_err(|_| ())?;
        let ready: bool = ready.parse().map_err(|_| ())?;
        let visible: bool = visible.parse().map_err(|_| ())?;
        let links: u64 = links.parse().map_err(|_| ())?;
        if session.is_empty()
            || revision == 0
            || (!self.session.is_empty() && *session != self.session)
        {
            return Err(());
        }
        match *kind {
            "EVENT" if id == 0 && !self.session.is_empty() => {
                if self.resync.is_some() {
                    // Even ignored events establish a lower bound for the
                    // snapshot. An older response cannot restore readiness.
                    self.revision = self.revision.max(revision);
                    return Ok(None);
                }
                if Some(revision) != self.revision.checked_add(1) {
                    self.core_ready = false;
                    self.revision = self.revision.max(revision);
                    self.last_id = self.last_id.checked_add(1).ok_or(())?;
                    self.resync = Some(self.last_id);
                    return Ok(Some(format!("CMD {} SNAPSHOT", self.last_id)));
                }
            }
            "SNAPSHOT"
                if revision >= self.revision
                    && (if self.session.is_empty() {
                        id == 0
                    } else {
                        self.resync == Some(id)
                    }) =>
            {
                self.session = session.to_string();
                self.resync = None;
            }
            _ => return Err(()),
        }
        self.revision = revision;
        self.core_ready = ready;
        let line = format!(
            "view revision={revision} core_ready={ready} visible={visible} links={links}\n"
        );
        let _ = io::stderr().write_all(line.as_bytes());
        Ok(None)
    }
}

fn receive(rx: &Receiver<String>) -> Result<String> {
    loop {
        let line = rx.recv_timeout(Duration::from_secs(6)).map_err(|_| ())?;
        if line != "PING" {
            return Ok(line);
        }
        send("PONG")?;
    }
}

fn run(view: &mut View) -> Result<()> {
    let mode = std::env::args().nth(1).unwrap_or_default();
    if mode == "partial" {
        io::stdout().write_all(b"HELLO 1").map_err(|_| ())?;
        return Ok(());
    }
    if mode == "stall" {
        // Do not start the reader thread: even a bounded queue would drain
        // the HELLO reply and several heartbeats before the parent times out.
        send("HELLO 1 events,cancel")?;
        thread::sleep(Duration::from_secs(8));
        return Err(());
    }
    let (tx, rx) = sync_channel(8);
    thread::spawn(move || {
        let mut input = io::stdin().lock();
        while let Ok(line) = frame(&mut input) {
            if tx.send(line).is_err() {
                break;
            }
        }
    });
    if mode == "version" {
        send("HELLO 2 events,cancel")?;
        if receive(&rx)? == "ERROR 0 incompatible" {
            eprintln!("version rejected");
        }
        return Ok(());
    }
    send("HELLO 1 events,cancel")?;
    if receive(&rx)? != "WELCOME 1 events,cancel" {
        return Err(());
    }
    view.apply(&receive(&rx)?)?;
    // Exercise both directions, including duplicate suppression, before
    // declaring the reference client ready.
    view.last_id = 1;
    view.resync = Some(1);
    send("CMD 1 SNAPSHOT")?;
    send("CMD 1 SNAPSHOT")?;
    loop {
        let line = receive(&rx)?;
        if line == "ERROR 1 duplicate" && view.resync.is_none() {
            send("READY")?;
        } else if let Some(command) = view.apply(&line)? {
            send(&command)?;
        }
    }
}

fn main() {
    let mut view = View::default();
    let _ = run(&mut view);
    view.core_ready = false;
    eprintln!("ui closed core_ready={}", view.core_ready);
}

#[cfg(test)]
mod tests {
    use super::*;
    #[test]
    fn bounded_and_complete() {
        assert_eq!(frame(&mut &b"PING\n"[..]), Ok("PING".to_string()));
        assert!(frame(&mut &b"PING"[..]).is_err());
        assert!(frame(&mut &b"PING\r\n"[..]).is_err());
        assert!(frame(&mut &vec![b'a'; 513][..]).is_err());
    }
    #[test]
    fn gap_invalidates_until_snapshot() {
        let mut v = View::default();
        v.apply("SNAPSHOT 0 demo 1 true false 0").unwrap();
        assert!(v.core_ready);
        assert_eq!(
            v.apply("EVENT 0 demo 3 true true 1").unwrap(),
            Some("CMD 1 SNAPSHOT".to_string())
        );
        assert_eq!(v.apply("EVENT 0 demo 4 true true 1").unwrap(), None);
        assert!(!v.core_ready);
        assert!(v.apply("SNAPSHOT 1 other 4 true true 1").is_err());
        assert!(v.apply("SNAPSHOT 2 demo 4 true true 1").is_err());
        assert!(v.apply("SNAPSHOT 1 demo 3 true true 1").is_err());
        assert!(!v.core_ready);
        v.apply("SNAPSHOT 1 demo 4 true true 1").unwrap();
        assert!(v.core_ready);
    }

    #[test]
    fn no_event_before_initial_snapshot_or_unrequested_reset() {
        let mut v = View::default();
        assert!(v.apply("EVENT 0 demo 1 true true 0").is_err());
        assert!(v.apply("SNAPSHOT 9 demo 1 true true 0").is_err());
        v.apply("SNAPSHOT 0 demo 1 true true 0").unwrap();
        assert!(v.apply("SNAPSHOT 0 demo 2 false true 0").is_err());
        v.apply("EVENT 0 demo 2 false true 0").unwrap();
        assert!(!v.core_ready);
    }
}
