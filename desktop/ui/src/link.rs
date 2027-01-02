//! Канал с Go через stdin и stdout. Запись и чтение в своих потоках, UI не блокируется.
use crate::protocol::{self, Action, Command, ProtocolError, Revisions, State};
use std::io::{BufReader, Write};
use std::sync::mpsc::{Sender, channel};
use std::thread;

/// Запрос UI к Go. Номер назначает поток записи, поэтому id растут в порядке строк.
#[derive(Debug, Clone, PartialEq, Eq)]
pub enum Request {
    Action(Action),
    Value(Action, serde_json::Value),
    Answer(Action, u64),
    Import(String),
    Select(String),
}

impl Request {
    pub(crate) fn into_command(self, id: u64) -> Command {
        match self {
            Request::Action(action) => Command::new(id, action),
            Request::Value(action, value) => Command {
                value: Some(value),
                ..Command::new(id, action)
            },
            Request::Answer(action, question) => Command {
                question: Some(question),
                ..Command::new(id, action)
            },
            Request::Import(url) => Command::import(id, url),
            Request::Select(server) => Command::select(id, server),
        }
    }
}

/// Почему канал закрыт.
#[derive(Debug)]
pub enum End {
    /// Go закрыл stdin: обычный выход.
    Eof,
    /// Строка не соответствует протоколу.
    Protocol(ProtocolError),
    /// Go больше не читает команды.
    Broken(String),
}

#[derive(Clone)]
pub struct Link {
    tx: Sender<Request>,
}

#[derive(serde::Serialize)]
struct Hello {
    #[serde(flatten)]
    command: Command,
    #[serde(skip_serializing_if = "std::ops::Not::not")]
    activate: bool,
}

fn hello(stream: bool, activate: Option<&str>) -> Hello {
    let mut command = Command::hello();
    if stream {
        command.version = Some(crate::catalog::VERSION);
    }
    Hello {
        command,
        activate: stream && activate == Some("1"),
    }
}

impl Link {
    pub fn send(&self, request: Request) {
        let _ = self.tx.send(request);
    }

    /// Сразу посылает hello, затем запускает чтение снимков.
    pub fn start(
        stream: bool,
        on_state: impl Fn(State, crate::catalog::Update, crate::catalog::Inbox) + Send + 'static,
        on_frame: impl Fn(crate::catalog::Frame) + Send + 'static,
        on_end: impl Fn(End) + Send + Sync + Clone + 'static,
    ) -> Self {
        let (tx, rx) = channel::<Request>();
        let hello = hello(stream, std::env::var("CROWN_UI_ACTIVATE").ok().as_deref());
        let activate = hello.activate;
        let writer_end = on_end.clone();
        thread::Builder::new()
            .name("crown-ui-writer".into())
            .spawn(move || {
                let mut out = std::io::stdout().lock();
                let mut write = |line: Result<Vec<u8>, ProtocolError>| -> Result<(), String> {
                    let line = line.map_err(|e| e.to_string())?;
                    out.write_all(&line)
                        .and_then(|_| out.flush())
                        .map_err(|e| e.to_string())
                };
                if let Err(e) = write(protocol::encode(&hello)) {
                    writer_end(End::Broken(e));
                    return;
                }
                let mut id = 1u64;
                for request in rx {
                    id += 1;
                    let command = request.into_command(id);
                    if let Err(e) = write(protocol::encode(&command)) {
                        writer_end(End::Broken(e));
                        return;
                    }
                }
            })
            .expect("spawn writer");
        thread::Builder::new()
            .name("crown-ui-reader".into())
            .spawn(move || {
                let mut input = BufReader::new(std::io::stdin().lock());
                let mut buf = Vec::new();
                let mut revisions = Revisions::default();
                if stream {
                    let mut reader = crate::catalog::Reader::new(activate);
                    loop {
                        match reader.read(&mut input, &mut buf, &on_frame) {
                            Ok(Some((state, update))) => {
                                on_state(state, update, std::mem::take(&mut reader.inbox))
                            }
                            Ok(None) => return on_end(End::Eof),
                            Err(e) => return on_end(End::Protocol(e)),
                        }
                    }
                }
                loop {
                    match protocol::read_line(&mut input, &mut buf)
                        .and_then(|more| more.then(|| protocol::decode_state(&buf)).transpose())
                    {
                        Ok(Some(state)) => {
                            if revisions.accept(state.revision) {
                                on_state(state, crate::catalog::Update::Full, Default::default());
                            }
                        }
                        Ok(None) => return on_end(End::Eof),
                        Err(e) => return on_end(End::Protocol(e)),
                    }
                }
            })
            .expect("spawn reader");
        Self { tx }
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use serde_json::{Value, json};

    #[test]
    fn activation_is_opt_in_for_catalog_hello_only() {
        let wire = |stream, flag| protocol::encode(&hello(stream, flag)).unwrap();
        for flag in [None, Some("0"), Some("true"), Some("1 "), Some("1")] {
            assert_eq!(
                wire(false, flag),
                b"{\"id\":1,\"action\":\"hello\",\"version\":2}\n"
            );
            if flag != Some("1") {
                assert_eq!(
                    wire(true, flag),
                    b"{\"id\":1,\"action\":\"hello\",\"version\":4}\n"
                );
            }
        }
        assert_eq!(
            wire(true, Some("1")),
            b"{\"id\":1,\"action\":\"hello\",\"version\":4,\"activate\":true}\n"
        );
    }

    #[test]
    fn private_controls_encode_as_version_four_value_objects() {
        for (name, value) in [
            (
                "routing",
                json!({"revision":"23","reconnect":false,"offset":8}),
            ),
            (
                "routing",
                json!({"revision":"24","reconnect":true,"service":{"id":"steam","direction":"vpn"}}),
            ),
            ("protection", json!({"revision":"9","tun":false})),
            ("protection", json!({"revision":"10","dns_cache":true})),
            ("startup", json!({"revision":"77","login":false})),
            ("startup", json!({"revision":"78","connect":true})),
            ("game", json!({"op":"tick","width":735})),
        ] {
            let request = crate::client::request(&format!("{name}:{value}")).unwrap();
            let wire = protocol::encode(&request.into_command(42)).unwrap();
            assert_eq!(wire.last(), Some(&b'\n'));
            assert_eq!(
                serde_json::from_slice::<Value>(&wire).unwrap(),
                json!({"id":42,"action":name,"value":value})
            );
        }
    }
}
