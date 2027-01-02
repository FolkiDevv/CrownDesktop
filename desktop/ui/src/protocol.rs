//! Кадрирование и проверка строк протокола Go ↔ CrownUI. Типы генерируются из схемы.
use std::fmt;
use std::io::{BufRead, Read};

include!(concat!(env!("OUT_DIR"), "/protocol.rs"));

const BOM: &[u8] = b"\xEF\xBB\xBF";

#[derive(Debug, PartialEq, Eq)]
pub enum ProtocolError {
    TooLong,
    Unterminated,
    Bom,
    Utf8,
    Json(String),
    Version(u64),
    Io(String),
}

impl fmt::Display for ProtocolError {
    fn fmt(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        match self {
            Self::TooLong => write!(f, "line longer than {MAX_LINE_BYTES} bytes"),
            Self::Unterminated => write!(f, "line without LF at end of stream"),
            Self::Bom => write!(f, "byte order mark in line"),
            Self::Utf8 => write!(f, "line is not UTF-8"),
            Self::Json(e) => write!(f, "invalid state: {e}"),
            Self::Version(v) => write!(f, "protocol version {v}, expected {PROTOCOL_VERSION}"),
            Self::Io(e) => write!(f, "io: {e}"),
        }
    }
}

impl Command {
    pub fn hello() -> Self {
        Self {
            id: 1,
            action: Action::Hello,
            url: None,
            server: None,
            question: None,
            value: None,
            version: Some(PROTOCOL_VERSION),
        }
    }
    pub fn new(id: u64, action: Action) -> Self {
        debug_assert!(!matches!(
            action,
            Action::Hello | Action::Import | Action::Select
        ));
        Self {
            id,
            action,
            url: None,
            server: None,
            question: None,
            value: None,
            version: None,
        }
    }
    pub fn import(id: u64, url: String) -> Self {
        Self {
            id,
            action: Action::Import,
            url: Some(url),
            server: None,
            question: None,
            value: None,
            version: None,
        }
    }
    /// Выбор сервера по непрозрачному id из снимка Go.
    pub fn select(id: u64, server: String) -> Self {
        Self {
            id,
            action: Action::Select,
            url: None,
            server: Some(server),
            question: None,
            value: None,
            version: None,
        }
    }
}

/// Строка для записи вместе с LF.
pub fn encode(command: &impl serde::Serialize) -> Result<Vec<u8>, ProtocolError> {
    let mut line = serde_json::to_vec(command).map_err(|e| ProtocolError::Json(e.to_string()))?;
    line.push(b'\n');
    if line.len() > MAX_LINE_BYTES {
        return Err(ProtocolError::TooLong);
    }
    Ok(line)
}

/// Поместится ли ссылка в одну строку при любом id.
pub fn import_fits(url: &str) -> bool {
    encode(&Command::import(u64::MAX, url.to_owned())).is_ok()
}

/// Читает одну строку без LF в `buf`. `Ok(false)` при чистом EOF.
pub fn read_line(reader: &mut impl BufRead, buf: &mut Vec<u8>) -> Result<bool, ProtocolError> {
    buf.clear();
    let n = reader
        .by_ref()
        .take(MAX_LINE_BYTES as u64)
        .read_until(b'\n', buf)
        .map_err(|e| ProtocolError::Io(e.to_string()))?;
    if n == 0 {
        return Ok(false);
    }
    if buf.last() != Some(&b'\n') {
        return Err(if n == MAX_LINE_BYTES {
            ProtocolError::TooLong
        } else {
            ProtocolError::Unterminated
        });
    }
    buf.pop();
    Ok(true)
}

// v4 uses the same inner State structure, but its private connection
// methods and selector rows are available only inside catalog::Packet.
fn legacy_state(state: State) -> Result<State, ProtocolError> {
    if state.scope != Scope::Proxy
        || state
            .servers
            .iter()
            .any(|row| matches!(row.availability, Availability::Auto | Availability::Country))
    {
        return Err(ProtocolError::Json(
            "private catalog value on the v2 stream".into(),
        ));
    }
    Ok(state)
}

pub fn decode_state(line: &[u8]) -> Result<State, ProtocolError> {
    if line.starts_with(BOM) {
        return Err(ProtocolError::Bom);
    }
    let text = std::str::from_utf8(line).map_err(|_| ProtocolError::Utf8)?;
    // Обычный снимок читаем сразу в State, без дерева Value для каждой строки серверов.
    if text.trim_start().starts_with('{')
        && let Ok(state) = serde_json::from_str::<State>(text)
        && state.version == PROTOCOL_VERSION
    {
        return legacy_state(state);
    }
    // Для других версий и ошибок сохраняем прежний порядок диагностики.
    let probe: serde_json::Value =
        serde_json::from_str(text).map_err(|e| ProtocolError::Json(e.to_string()))?;
    match probe.get("version").and_then(serde_json::Value::as_u64) {
        Some(PROTOCOL_VERSION) => {}
        Some(other) => return Err(ProtocolError::Version(other)),
        None => return Err(ProtocolError::Json("missing version".into())),
    }
    legacy_state(serde_json::from_value(probe).map_err(|e| ProtocolError::Json(e.to_string()))?)
}

/// Пропускает устаревшие снимки.
#[derive(Default)]
pub struct Revisions {
    last: Option<u64>,
}

impl Revisions {
    pub fn accept(&mut self, revision: u64) -> bool {
        if self.last.is_some_and(|last| revision <= last) {
            return false;
        }
        self.last = Some(revision);
        true
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use std::io::Cursor;

    const SAMPLE: &str = r#"{"version":2,"revision":1,"visible":true,"phase":"empty","server":"","group":"","pending":"","error":"","seconds":0,"rx":0,"tx":0,"port":2081,"listen":"127.0.0.1","scope":"proxy","servers":[]}"#;

    #[test]
    fn hello_is_exact_first_line() {
        assert_eq!(
            encode(&Command::hello()).unwrap(),
            b"{\"id\":1,\"action\":\"hello\",\"version\":2}\n"
        );
    }

    #[test]
    fn commands_have_lowercase_actions_and_no_extra_fields() {
        assert_eq!(
            encode(&Command::new(7, Action::Disconnect)).unwrap(),
            b"{\"id\":7,\"action\":\"disconnect\"}\n"
        );
        let line = encode(&Command::import(2, "https://a.test/s?x=\"1\"".into())).unwrap();
        assert_eq!(
            line,
            b"{\"id\":2,\"action\":\"import\",\"url\":\"https://a.test/s?x=\\\"1\\\"\"}\n"
        );
        for a in Action::ALL {
            assert_eq!(a.as_str(), a.as_str().to_ascii_lowercase());
            assert_eq!(Action::parse(a.as_str()), Some(*a));
        }
    }

    #[test]
    fn line_limit_counts_lf() {
        let overhead = encode(&Command::import(9, String::new())).unwrap().len();
        let fits = "a".repeat(MAX_LINE_BYTES - overhead);
        assert_eq!(
            encode(&Command::import(9, fits.clone())).unwrap().len(),
            MAX_LINE_BYTES
        );
        assert_eq!(
            encode(&Command::import(9, fits + "a")),
            Err(ProtocolError::TooLong)
        );
        assert!(!import_fits(&"a".repeat(MAX_LINE_BYTES)));
        assert!(import_fits("https://example.test/sub"));
    }

    #[test]
    fn sample_state_decodes() {
        let s = decode_state(SAMPLE.as_bytes()).unwrap();
        assert_eq!(s.phase, Phase::Empty);
        assert_eq!(s.port, 2081);
        assert!(s.visible);
    }

    #[test]
    fn plain_v2_never_accepts_private_connection_methods() {
        for method in ["manual", "system", "tun"] {
            let frame = SAMPLE.replace("\"proxy\"", &format!("\"{method}\""));
            assert!(matches!(
                decode_state(frame.as_bytes()),
                Err(ProtocolError::Json(_))
            ));
        }
        assert_eq!(decode_state(SAMPLE.as_bytes()).unwrap().scope, Scope::Proxy);
    }

    #[test]
    fn mismatches_are_errors() {
        let v1 = SAMPLE.replace("\"version\":2", "\"version\":1");
        assert_eq!(decode_state(v1.as_bytes()), Err(ProtocolError::Version(1)));
        let mut bom = BOM.to_vec();
        bom.extend_from_slice(SAMPLE.as_bytes());
        assert_eq!(decode_state(&bom), Err(ProtocolError::Bom));
        assert_eq!(decode_state(b"\xff\xfe"), Err(ProtocolError::Utf8));
        for bad in [
            SAMPLE.replace("\"empty\"", "\"online\""),
            SAMPLE.replace("\"port\":2081", "\"port\":2081,\"extra\":1"),
            SAMPLE.replace(",\"port\":2081", ""),
            SAMPLE.replace("\"rx\":0", "\"rx\":-1"),
            SAMPLE.replace("\"port\":2081", "\"port\":70000"),
            SAMPLE.replace("\"proxy\"", "\"tun\""),
            SAMPLE.replace(",\"servers\":[]", ""),
            SAMPLE.replace(
                "\"servers\":[]",
                r#""servers":[{"id":"a","name":"x","availability":"available","selected":true,"selectable":false,"host":"10.0.0.1"}]"#,
            ),
        ] {
            assert!(
                matches!(decode_state(bad.as_bytes()), Err(ProtocolError::Json(_))),
                "{bad}"
            );
        }
    }

    #[test]
    fn reader_frames_lines() {
        let mut input = Cursor::new(format!("{SAMPLE}\n{SAMPLE}\n").into_bytes());
        let mut buf = Vec::new();
        assert!(read_line(&mut input, &mut buf).unwrap());
        assert_eq!(buf, SAMPLE.as_bytes());
        assert!(read_line(&mut input, &mut buf).unwrap());
        assert!(!read_line(&mut input, &mut buf).unwrap());

        let mut cut = Cursor::new(b"{\"version\"".to_vec());
        assert_eq!(
            read_line(&mut cut, &mut buf),
            Err(ProtocolError::Unterminated)
        );

        let mut exact = vec![b' '; MAX_LINE_BYTES - 1];
        exact.push(b'\n');
        assert!(read_line(&mut Cursor::new(exact), &mut buf).unwrap());
        let mut long = vec![b' '; MAX_LINE_BYTES];
        long.push(b'\n');
        assert_eq!(
            read_line(&mut Cursor::new(long), &mut buf),
            Err(ProtocolError::TooLong)
        );
    }

    #[test]
    fn stale_revisions_are_skipped() {
        let mut r = Revisions::default();
        assert!(r.accept(3));
        assert!(!r.accept(3));
        assert!(!r.accept(2));
        assert!(r.accept(10));
    }

    #[test]
    fn golden_examples_match_schema_types() {
        let commands = include_str!("../schema/examples/commands.jsonl");
        let mut lines = commands.lines();
        assert_eq!(
            lines.next(),
            Some(
                std::str::from_utf8(&encode(&Command::hello()).unwrap())
                    .unwrap()
                    .trim_end()
            )
        );
        let encoded = |c: &Command| String::from_utf8(encode(c).unwrap()).unwrap();
        assert_eq!(
            lines.clone().last().map(|l| format!("{l}\n")),
            Some(encoded(&Command::select(10, "7f3a9c21d0e4b5a6".into())))
        );
        for (line, action) in lines.zip(Action::ALL.iter().skip(1)) {
            let command: Command = serde_json::from_str(line).unwrap();
            assert_eq!(command.action, *action);
            let again = encode(&command).unwrap();
            assert_eq!(&again[..again.len() - 1], line.as_bytes());
        }
        let mut revisions = Revisions::default();
        let states = include_str!("../schema/examples/states.jsonl");
        let phases: Vec<Phase> = states
            .lines()
            .map(|l| decode_state(l.as_bytes()).unwrap())
            .inspect(|s| assert!(revisions.accept(s.revision)))
            .map(|s| s.phase)
            .collect();
        for p in Phase::ALL {
            assert!(phases.contains(p), "{p:?} missing from examples");
        }
        for line in include_str!("../schema/examples/invalid-states.jsonl").lines() {
            assert!(decode_state(line.as_bytes()).is_err(), "{line}");
        }
    }
}
