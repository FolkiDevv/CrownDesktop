//! Канал с Go через stdin и stdout. Запись и чтение в своих потоках, UI не блокируется.
use crate::protocol::{self, Action, Command, ProtocolError, Revisions, State};
use std::io::{BufReader, Write};
use std::sync::mpsc::{Sender, channel};
use std::thread;

/// Запрос UI к Go. Номер назначает поток записи, поэтому id растут в порядке строк.
#[derive(Debug, Clone, PartialEq, Eq)]
pub enum Request {
    Action(Action),
    Import(String),
    Select(String),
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

impl Link {
    pub fn send(&self, request: Request) {
        let _ = self.tx.send(request);
    }

    /// Сразу посылает hello, затем запускает чтение снимков.
    pub fn start(
        on_state: impl Fn(State) + Send + 'static,
        on_end: impl Fn(End) + Send + Sync + Clone + 'static,
    ) -> Self {
        let (tx, rx) = channel::<Request>();
        let writer_end = on_end.clone();
        thread::Builder::new()
            .name("crown-ui-writer".into())
            .spawn(move || {
                let mut out = std::io::stdout().lock();
                let mut write = |command: &Command| -> Result<(), String> {
                    let line = protocol::encode(command).map_err(|e| e.to_string())?;
                    out.write_all(&line)
                        .and_then(|_| out.flush())
                        .map_err(|e| e.to_string())
                };
                if let Err(e) = write(&Command::hello()) {
                    writer_end(End::Broken(e));
                    return;
                }
                let mut id = 1u64;
                for request in rx {
                    id += 1;
                    let command = match request {
                        Request::Action(action) => Command::new(id, action),
                        Request::Import(url) => Command::import(id, url),
                        Request::Select(server) => Command::select(id, server),
                    };
                    if let Err(e) = write(&command) {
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
                loop {
                    match protocol::read_line(&mut input, &mut buf)
                        .and_then(|more| more.then(|| protocol::decode_state(&buf)).transpose())
                    {
                        Ok(Some(state)) => {
                            if revisions.accept(state.revision) {
                                on_state(state);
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
