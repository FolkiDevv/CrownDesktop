//! Only a new Go library can offer this one check. No local history.
//! The regular clipboard never supplies the answer to a question.
use crate::{
    App,
    catalog::Home,
    client,
    link::Request,
    protocol::{Action, Phase, State},
};
use serde_json::{Value, json};
use slint::{ComponentHandle, winit_030::WinitWindowAccessor};
use std::time::{Duration, Instant};

fn foreground(focused: bool, visible: Option<bool>, minimized: Option<bool>) -> bool {
    focused && visible == Some(true) && minimized == Some(false)
}

#[derive(serde::Deserialize, Clone, PartialEq, Eq)]
#[serde(deny_unknown_fields)]
pub struct Grant {
    stage: String,
    token: String,
}
impl Grant {
    pub fn question(&self) -> bool {
        self.stage == "question"
    }
    pub fn valid(&self, s: &State, h: Option<&Home>, q: u64, count: u8) -> bool {
        self.token.len() == 32
            && self
                .token
                .bytes()
                .all(|b| b.is_ascii_digit() || matches!(b, b'a'..=b'f'))
            && h.is_some_and(|h| !h.vm && !h.onboarded && !h.save_failed)
            && s.visible
            && s.scope == crate::protocol::Scope::Manual
            && s.phase == Phase::Empty
            && s.port == 0
            && s.server.is_empty()
            && s.group.is_empty()
            && s.error.is_empty()
            && s.servers.is_empty()
            && match self.stage.as_str() {
                "wait" | "read" => q == 0 && count == 0,
                "question" => q > 0 && count == 1,
                _ => false,
            }
    }
    fn reply(&self, op: &str, value: Value) -> Request {
        Request::Value(
            Action::Pages,
            json!({"welcome":{"token":self.token,(op):value}}),
        )
    }
    fn dismiss(&self) -> Request {
        self.reply("dismiss", true.into())
    }
}

// Do not transfer a clipboard dump, prose with a link, files, invitation
// commands or arbitrary encoded text. Manual Paste retains the wider grammar.
fn candidate(text: &str) -> Option<&str> {
    if text.len() > 4096 {
        return None;
    }
    let text = text.trim();
    if !text
        .bytes()
        .all(|b| b.is_ascii_graphic() && !matches!(b, b'"' | b'\\' | b'<' | b'>'))
    {
        return None;
    }
    let (kind, body) = text.split_once("://")?;
    let authority = body.split(['/', '?', '#']).next()?;
    let host = match kind {
        "https"
            if !authority.contains('@')
                && body.len() > authority.len() + 1
                && !body[authority.len()..].starts_with('#') =>
        {
            authority
        }
        "ss" | "socks" | "socks5" | "vless" | "trojan" | "tuic" | "hy2" | "hysteria2"
        | "anytls" => {
            let (auth, server) = authority.split_once('@')?;
            if auth.is_empty() || server.contains('@') || !server.contains(':') {
                return None;
            }
            server
        }
        _ => return None,
    };
    let host = if let Some((name, port)) = host.rsplit_once(':') {
        if !port.bytes().all(|b| b.is_ascii_digit()) || port.parse::<u16>().ok()? == 0 {
            return None;
        }
        name
    } else {
        host
    };
    if !host.contains('.')
        || host.len() > 253
        || host.split('.').any(|label| {
            label.is_empty()
                || label.len() > 63
                || label.starts_with('-')
                || label.ends_with('-')
                || !label
                    .bytes()
                    .all(|b| b.is_ascii_alphanumeric() || b == b'-')
        })
    {
        return None;
    }
    Some(text)
}

pub enum Opportunity {
    Initial,
    Waiting,
    Ready(Instant),
    Submitted,
    Question,
    Done,
}

impl Opportunity {
    pub fn launch() -> Self {
        if cfg!(test) || !std::env::args().any(|arg| arg == "--welcome-guard") || !guard_live() {
            Self::Done
        } else {
            Self::Initial
        }
    }
    fn answer(&mut self, grant: &Grant, eligible: bool, q: u64) -> Request {
        let old = std::mem::replace(self, Self::Done);
        if matches!(old, Self::Question) && eligible && grant.question() && q != 0 {
            grant.reply("confirm", q.into())
        } else {
            grant.dismiss()
        }
    }
    fn read(
        &mut self,
        grant: &Grant,
        eligible: bool,
        read: impl FnOnce() -> Option<String>,
    ) -> Request {
        let old = std::mem::replace(self, Self::Done);
        if eligible
            && grant.stage == "read"
            && matches!(old,Self::Ready(t) if t.elapsed()<Duration::from_secs(2))
            && let Some(raw) = read()
            && let Some(text) = candidate(&raw)
        {
            *self = Self::Submitted;
            return grant.reply("text", text.into());
        }
        grant.dismiss()
    }
}

#[cfg(any(target_os = "macos", target_os = "linux"))]
fn guard_live() -> bool {
    #[cfg(target_os = "macos")]
    use std::path::PathBuf;
    // Only the sibling owner starts the paired renderer with an empty pipe
    // on fd 3. No clipboard access on a standalone catalog or a dead owner.
    // SAFETY: getppid has no preconditions.
    let parent = unsafe { libc::getppid() };
    let Ok(me) = std::env::current_exe() else {
        return false;
    };
    #[cfg(target_os = "linux")]
    let Ok(path) = std::fs::read_link(format!("/proc/{parent}/exe")) else {
        return false;
    };
    #[cfg(target_os = "macos")]
    let path = {
        use std::{ffi::OsStr, os::unix::ffi::OsStrExt};
        let mut buf = [0u8; 4096];
        // SAFETY: the writable buffer has the indicated size and is used only on success.
        if unsafe { libc::proc_pidpath(parent, buf.as_mut_ptr().cast(), buf.len() as u32) } <= 0 {
            return false;
        }
        let Some(end) = buf.iter().position(|b| *b == 0) else {
            return false;
        };
        PathBuf::from(OsStr::from_bytes(&buf[..end]))
    };
    if parent <= 1 || path != me.with_file_name("Crown") {
        return false;
    }
    // A zero-time readiness check only on the revocation descriptor. No
    // retries. Any queued data, error, missing descriptor or hangup vetoes.
    let mut fd = libc::pollfd {
        fd: 3,
        events: libc::POLLIN,
        revents: 0,
    };
    // SAFETY: all descriptors are borrowed. fstat initializes a single stat
    // on success. poll borrows one writable entry for the duration of the call.
    unsafe {
        let mut stat = std::mem::MaybeUninit::uninit();
        [0, 1, 3].into_iter().all(|i| {
            libc::fstat(i, stat.as_mut_ptr()) == 0
                && stat.assume_init_ref().st_mode & libc::S_IFMT == libc::S_IFIFO
        }) && libc::fcntl(3, libc::F_SETFD, libc::FD_CLOEXEC) == 0
            && libc::poll(&mut fd, 1, 0) == 0
    }
}
#[cfg(not(any(target_os = "macos", target_os = "linux")))]
fn guard_live() -> bool {
    false
}

impl App {
    fn original_welcome(&self, question: bool) -> bool {
        let w = self.window();
        !self.ended
            && self.shown
            && !self.pending_import
            && self.tray_choice.is_none()
            && w.get_has_stream()
            && w.get_welcome_visible()
            && !w.get_welcome_interrupted()
            && (question || (client::can_import(w) && w.get_s().welcome))
            && w.window().with_winit_window(|native| {
                foreground(
                    native.has_focus(),
                    native.is_visible(),
                    native.is_minimized(),
                )
            }) == Some(true)
            && guard_live()
    }

    pub fn dismiss_welcome(&mut self) {
        if !matches!(self.welcome, Opportunity::Done)
            && let Some(grant) = &self.inbox.welcome
        {
            self.link.send(grant.dismiss());
        }
        self.welcome = Opportunity::Done;
    }

    fn ready_welcome(&mut self) {
        if !matches!(self.welcome, Opportunity::Waiting) {
            return;
        }
        if let Some(grant) = &self.inbox.welcome
            && grant.stage == "wait"
            && self.original_welcome(false)
        {
            self.welcome = Opportunity::Ready(Instant::now());
            self.link.send(grant.reply("ready", true.into()));
        } else {
            self.dismiss_welcome()
        }
    }

    pub fn observe_welcome(&mut self) {
        let Some(grant) = self.inbox.welcome.clone() else {
            self.welcome = Opportunity::Done;
            return;
        };
        match (&self.welcome, grant.stage.as_str()) {
            (Opportunity::Initial, "wait") => {
                self.welcome = Opportunity::Waiting;
                // Allow the initial map and the optional holiday splash to finish.
                slint::Timer::single_shot(Duration::from_millis(2200), || {
                    crate::with_app(App::ready_welcome)
                });
            }
            (Opportunity::Waiting | Opportunity::Ready(_), "wait")
            | (Opportunity::Submitted, "read")
            | (Opportunity::Question, "question") => {}
            (Opportunity::Ready(_), "read") => {
                let eligible = self.original_welcome(false);
                let mut flow = std::mem::replace(&mut self.welcome, Opportunity::Done);
                let response = flow.read(&grant, eligible, || {
                    // Opening the display may take time. Recheck before
                    // using the same regular clipboard as explicit Paste.
                    self.clipboard()?;
                    if !self.original_welcome(false) {
                        return None;
                    }
                    self.clipboard.as_mut()?.get_text().ok()
                });
                self.welcome = flow;
                if matches!(self.welcome, Opportunity::Submitted) && !self.original_welcome(false) {
                    self.dismiss_welcome()
                } else {
                    self.link.send(response)
                }
            }
            (Opportunity::Submitted, "question") if self.original_welcome(true) => {
                self.welcome = Opportunity::Question
            }
            _ => {
                self.welcome = Opportunity::Done;
                self.link.send(grant.dismiss());
            }
        }
    }
    pub fn answer_welcome(&mut self, yes: bool) {
        if let Some(grant) = &self.inbox.welcome {
            let eligible = yes && self.original_welcome(true);
            self.link
                .send(self.welcome.answer(grant, eligible, self.inbox.question));
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::protocol::{self, Scope};
    const SUB: &str = "https://panel.example.test/sub?token=test-only";
    const LINK: &str = "ss://YWVzLTEyOC1nY206cGFzcw@one.example.test:4888#DE";
    fn grant(stage: &str) -> Grant {
        Grant {
            stage: stage.into(),
            token: "1".repeat(32),
        }
    }
    fn wire(req: Request) -> Value {
        let bytes = protocol::encode(&req.into_command(u64::MAX)).unwrap();
        serde_json::from_slice::<Value>(&bytes).unwrap()["value"]["welcome"].clone()
    }

    #[test]
    fn first_welcome_clipboard_offer() {
        let mut flow = Opportunity::Ready(Instant::now());
        let mut reads = 0;
        let mut clipboard = SUB;
        let r = flow.read(&grant("read"), true, || {
            reads += 1;
            Some(clipboard.into())
        });
        clipboard = LINK;
        assert_eq!(wire(r)["text"], SUB);
        assert!(matches!(flow, Opportunity::Submitted));
        let mut replay = Opportunity::Submitted;
        assert_eq!(
            wire(replay.read(&grant("read"), true, || {
                reads += 1;
                Some(clipboard.into())
            }))["dismiss"],
            true
        );
        flow = Opportunity::Question;
        assert_eq!(
            wire(flow.answer(&grant("question"), true, 1)),
            json!({"token":"1".repeat(32),"confirm":1})
        );
        assert_eq!(
            wire(flow.answer(&grant("question"), true, 1))["dismiss"],
            true
        );
        assert_eq!(reads, 1);
    }
    #[test]
    fn inactive_and_replaced_never_read() {
        for (focus, visible, minimized) in [
            (false, Some(true), Some(false)),
            (true, None, None),
            (true, Some(false), Some(false)),
            (true, Some(true), Some(true)),
            (true, Some(true), None),
        ] {
            let mut flow = Opportunity::Ready(Instant::now());
            assert_eq!(
                wire(flow.read(
                    &grant("read"),
                    foreground(focus, visible, minimized),
                    || panic!("inactive")
                ))["dismiss"],
                true
            );
            assert_eq!(
                wire(flow.read(&grant("read"), true, || panic!("refocused")))["dismiss"],
                true
            );
        }
        for mut flow in [
            Opportunity::launch(),
            Opportunity::Initial,
            Opportunity::Waiting,
            Opportunity::Ready(Instant::now() - Duration::from_secs(3)),
            Opportunity::Submitted,
            Opportunity::Question,
            Opportunity::Done,
        ] {
            assert_eq!(
                wire(flow.read(&grant("read"), true, || panic!("stale")))["dismiss"],
                true
            );
        }
        let mut flow = Opportunity::Question;
        assert_eq!(
            wire(flow.answer(&grant("question"), false, 1))["dismiss"],
            true
        );
    }
    #[test]
    fn denial_and_unrelated_text_stay_local() {
        for text in [
            None,
            Some(""),
            Some("email and https://panel.example.test/sub"),
            Some("https://bad.example.test/\nprivate"),
            Some("crown://addsub?url=x"),
            Some("https://user:pw@example.test/sub"),
            Some("https://example.test:0/x"),
            Some("https://.example.test/x"),
            Some("https://example.test/"),
            Some("file:///data"),
            Some("ssh://foo.example.test/private"),
            Some("ss://bad"),
            Some("https://example.test/\0private"),
            Some("ordinary message"),
        ] {
            let mut flow = Opportunity::Ready(Instant::now());
            let response = flow.read(&grant("read"), true, || text.map(str::to_owned));
            assert_eq!(
                wire(response),
                json!({"token":"1".repeat(32),"dismiss":true})
            );
            flow.read(&grant("read"), true, || panic!("retry"));
        }
        assert!(candidate(&format!("{SUB}{}", "a".repeat(4096))).is_none());
        assert_eq!(candidate(LINK), Some(LINK));
        assert_eq!(candidate(SUB), Some(SUB));
    }
    #[test]
    fn vm_and_existing_profiles_cannot_supply_grants() {
        let mut s:State=serde_json::from_value(json!({"version":2,"revision":1,"visible":true,"phase":"empty","server":"","group":"","pending":"","error":"","seconds":0,"rx":0,"tx":0,"port":0,"listen":"127.0.0.1","scope":"manual","servers":[]})).unwrap();
        let g = grant("wait");
        let mut home = Home::default();
        assert!(g.valid(&s, Some(&home), 0, 0));
        assert!(!g.valid(&s, None, 0, 0));
        assert!(!g.valid(&s, Some(&home), 1, 1));
        assert!(!grant("retry").valid(&s, Some(&home), 0, 0));
        home.vm = true;
        assert!(!g.valid(&s, Some(&home), 0, 0));
        home.vm = false;
        home.onboarded = true;
        assert!(!g.valid(&s, Some(&home), 0, 0));
        home.onboarded = false;
        s.visible = false;
        assert!(!g.valid(&s, Some(&home), 0, 0));
        s.visible = true;
        s.scope = Scope::Proxy;
        assert!(!g.valid(&s, Some(&home), 0, 0));
        assert!(client::request("pages:{\"welcome\":{\"ready\":true}}").is_none());
    }
}
