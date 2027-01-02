//! One local intent for one visible Sources offer. Only Rust sees the
//! owner capability. Slint receives a local generation for stale callbacks.
use crate::{
    catalog::Source,
    link::Request,
    protocol::{Action, Phase, State},
    ui::{CrownWindow, PagesBridge},
};
use serde_json::{Value, json};
use slint::ComponentHandle;
use std::{cell::RefCell, collections::HashSet, rc::Rc, time::Duration};

#[derive(PartialEq, Eq)]
struct Offer {
    source: Source,
    disabled: bool,
    card: Option<(String, String, String)>,
    selected: Option<String>,
}

impl Offer {
    fn read(state: &State, source: &Source, pages: &Value) -> Option<Self> {
        if !matches!(state.phase, Phase::Ready | Phase::Empty | Phase::Failed)
            || !source.removable_view(state)
            || !pages.get("can_remove_source")?.as_bool()?
            || pages.get("source_id")?.as_u64()? != source.id
        {
            return None;
        }
        let card = if let Some(cards) = pages.get("cards") {
            let revision = cards.get("revision")?.as_str()?;
            let handle = cards.get("source").map_or(Some(""), Value::as_str)?;
            let label = cards.get("label").map_or(Some(""), Value::as_str)?;
            if !super::cards::valid_revision(revision)
                || (!handle.is_empty() && !super::cards::handle(handle))
            {
                return None;
            }
            Some((revision.into(), handle.into(), label.into()))
        } else {
            None
        };
        let mut selected = state.servers.iter().filter(|s| s.selected);
        let id = selected.next().map(|s| s.id.clone());
        if selected.next().is_some() {
            return None;
        }
        Some(Self {
            source: source.clone(),
            disabled: pages.get("disabled")?.as_bool()?,
            card,
            selected: id,
        })
    }
}

#[derive(Clone, Eq, PartialEq, Hash)]
struct Token(String);

impl Token {
    fn read(value: &Value) -> Option<Self> {
        let s = value.as_str()?;
        (s.len() == 32
            && s.bytes()
                .all(|c| c.is_ascii_hexdigit() && !c.is_ascii_uppercase()))
        .then(|| Self(s.into()))
    }

    fn answer(self, confirm: bool) -> Request {
        Request::Value(
            Action::Pages,
            if confirm {
                json!({"confirm_remove_source":self.0})
            } else {
                json!({"cancel_remove_source":self.0})
            },
        )
    }
}

#[derive(Default)]
enum Intent {
    #[default]
    Idle,
    Waiting,
    Prompt(Token),
}

#[derive(Default)]
struct Flow {
    offer: Option<Offer>,
    intent: Intent,
    generation: u64,
    armed: bool,
    // A dismissed request cannot be retried on the same view until its
    // response has been discarded. The wire protocol has no request echo.
    draining: HashSet<u64>,
    retired: HashSet<Token>,
}

impl Flow {
    fn available(&self) -> bool {
        self.offer
            .as_ref()
            .is_some_and(|o| !self.draining.contains(&o.source.id))
            && matches!(self.intent, Intent::Idle)
    }

    fn request(&mut self) -> Option<Request> {
        if !self.available() {
            return None;
        }
        let id = self.offer.as_ref()?.source.id;
        self.generation = self.generation.checked_add(1)?;
        self.intent = Intent::Waiting;
        Some(Request::Value(
            Action::Pages,
            json!({"request_remove_source":id}),
        ))
    }

    fn finish(&mut self, confirm: bool) -> Option<Request> {
        self.armed = false;
        match std::mem::take(&mut self.intent) {
            Intent::Waiting => {
                self.draining
                    .extend(self.offer.as_ref().map(|o| o.source.id));
                None
            }
            Intent::Prompt(token) => {
                self.offer = None;
                self.retired.insert(token.clone());
                Some(token.answer(confirm))
            }
            Intent::Idle => None,
        }
    }

    fn decide(&mut self, generation: &str, confirm: bool) -> Option<Request> {
        if self.generation.to_string() != generation || (confirm && !self.armed) {
            return None;
        }
        self.finish(confirm)
    }

    fn observe(&mut self, mut offer: Option<Offer>, pages: Option<&Value>) -> Vec<Request> {
        let mut send = Vec::new();
        let raw = pages.and_then(|p| p.get("remove_source_token"));
        let token = raw.and_then(Token::read);
        if raw.is_some() && token.is_none() {
            offer = None;
        }
        let lost = matches!(&self.intent, Intent::Prompt(t) if token.as_ref() != Some(t));
        if self.offer != offer || lost {
            send.extend(self.finish(false));
        }
        self.offer = offer;
        if let Some(token) = token {
            if matches!(&self.intent, Intent::Prompt(t) if *t==token) {
                return send;
            }
            if matches!(self.intent, Intent::Waiting) && !self.retired.contains(&token) {
                self.intent = Intent::Prompt(token);
            } else {
                send.extend(self.finish(false));
                self.offer = None;
                if let Some(id) = pages.and_then(|p| p.get("source_id")?.as_u64()) {
                    self.draining.remove(&id);
                }
                // Late, unsolicited, replaced or inherited after a restart.
                if self.retired.insert(token.clone()) {
                    send.push(token.answer(false));
                }
            }
        }
        send
    }
}

pub(crate) struct Removal {
    flow: RefCell<Flow>,
    send: Box<dyn Fn(Request)>,
}

impl Removal {
    pub(crate) fn install(w: &CrownWindow, send: impl Fn(Request) + 'static) -> Rc<Self> {
        let this = Rc::new(Self {
            flow: RefCell::default(),
            send: Box::new(send),
        });
        let b = w.global::<PagesBridge>();
        let (me, weak) = (this.clone(), w.as_weak());
        b.on_request_removal(move || {
            if let Some(w) = weak.upgrade()
                && w.get_removal_visible()
                && !w.global::<PagesBridge>().get_removal_guard()
            {
                let request = me.flow.borrow_mut().request();
                me.publish(&w, request);
            }
        });
        let (me, weak) = (this.clone(), w.as_weak());
        b.on_decide_removal(move |generation, confirm| {
            if let Some(w) = weak.upgrade() {
                let request = me
                    .flow
                    .borrow_mut()
                    .decide(&generation, confirm && w.get_removal_visible());
                me.publish(&w, request);
            }
        });
        let (me, weak) = (this.clone(), w.as_weak());
        b.on_dismiss_removal(move || {
            if let Some(w) = weak.upgrade() {
                me.dismiss(&w);
            }
        });
        let (me, weak) = (this.clone(), w.as_weak());
        b.on_prompt_mounted(move |generation| {
            let (me, weak) = (me.clone(), weak.clone());
            // Start the guard when the new control actually mounts, not
            // when the user requested it or while waiting on the pipe.
            slint::Timer::single_shot(Duration::from_millis(650), move || {
                if let Some(w) = weak.upgrade()
                    && w.get_removal_visible()
                {
                    let mut flow = me.flow.borrow_mut();
                    if generation == flow.generation.to_string()
                        && matches!(flow.intent, Intent::Prompt(_))
                    {
                        flow.armed = true;
                        w.global::<PagesBridge>().set_removal_armed(true);
                    }
                }
            });
        });
        this
    }

    pub(crate) fn update(
        &self,
        w: &CrownWindow,
        state: Option<&State>,
        source: Option<&Source>,
        pages: Option<&Value>,
    ) {
        let offer = state
            .zip(source)
            .zip(pages)
            .and_then(|((state, source), pages)| {
                let b = w.global::<PagesBridge>();
                if !w.get_removal_visible() || b.get_source_id() != source.id.to_string() {
                    return None;
                }
                Offer::read(state, source, pages)
            });
        let send = self.flow.borrow_mut().observe(offer, pages);
        self.publish(w, send);
    }

    pub(crate) fn dismiss(&self, w: &CrownWindow) {
        let send = self.flow.borrow_mut().finish(false);
        self.publish(w, send);
    }

    fn publish(&self, w: &CrownWindow, send: impl IntoIterator<Item = Request>) {
        let b = w.global::<PagesBridge>();
        let flow = self.flow.borrow();
        if matches!(flow.intent, Intent::Idle)
            && (b.get_removal_waiting() || !b.get_removal_session().is_empty())
        {
            // Swallow a second pointer release over newly exposed controls.
            b.set_removal_guard(true);
            let weak = w.as_weak();
            slint::Timer::single_shot(Duration::from_millis(550), move || {
                if let Some(w) = weak.upgrade() {
                    w.global::<PagesBridge>().set_removal_guard(false);
                }
            });
        }
        b.set_can_remove_source(flow.available());
        b.set_removal_armed(flow.armed);
        b.set_removal_waiting(matches!(flow.intent, Intent::Waiting));
        b.set_removal_session(if matches!(flow.intent, Intent::Prompt(_)) {
            flow.generation.to_string().into()
        } else {
            Default::default()
        });
        drop(flow);
        for request in send {
            (self.send)(request);
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::protocol::decode_state;

    fn sample() -> State {
        let line = include_str!("../../schema/examples/states.jsonl")
            .lines()
            .next()
            .unwrap();
        decode_state(line.as_bytes()).unwrap()
    }
    fn source(id: u64) -> Source {
        serde_json::from_value(
            json!({"id":id,"position":1,"count":2,"host":"first.example","action":"refresh"}),
        )
        .unwrap()
    }
    fn pages() -> Value {
        json!({"source_id":17,"disabled":false,"can_remove_source":true})
    }
    fn reply(n: u64) -> Value {
        let mut p = pages();
        p["remove_source_token"] = format!("{n:032x}").into();
        p
    }
    fn observe(flow: &mut Flow, p: &Value) -> Vec<Request> {
        flow.observe(Offer::read(&sample(), &source(17), p), Some(p))
    }
    fn sent(request: &Request, key: &str, v: &Value) -> bool {
        matches!(request,Request::Value(Action::Pages,value) if value.as_object().is_some_and(|o|o.len()==1) && value.get(key)==Some(v))
    }
    fn start() -> Flow {
        let mut f = Flow::default();
        assert!(observe(&mut f, &pages()).is_empty());
        assert!(sent(
            &f.request().unwrap(),
            "request_remove_source",
            &json!(17)
        ));
        assert!(f.request().is_none());
        f
    }
    #[test]
    fn removal_needs_current_eligible_offer() {
        let mut state = sample();
        for p in [
            Value::Null,
            json!({}),
            json!({"source_id":17,"disabled":false}),
            json!({"source_id":17,"can_remove_source":true}),
        ] {
            assert!(Offer::read(&state, &source(17), &p).is_none());
        }
        for (field, v) in [
            ("can_remove_source", json!(false)),
            ("can_remove_source", json!(1)),
            ("source_id", json!("17")),
            ("source_id", json!(0)),
            ("source_id", json!(18)),
            ("disabled", Value::Null),
            ("cards", json!({"revision":"0"})),
        ] {
            let mut p = pages();
            p[field] = v;
            assert!(Offer::read(&state, &source(17), &p).is_none());
        }
        for phase in [
            Phase::Connected,
            Phase::Connecting,
            Phase::Importing,
            Phase::Stopping,
        ] {
            state.phase = phase;
            assert!(Offer::read(&state, &source(17), &pages()).is_none());
        }
        state.phase = Phase::Ready;
        state.visible = false;
        assert!(Offer::read(&state, &source(17), &pages()).is_none());
        let mut p = pages();
        p["source_id"] = i64::MAX.into();
        let mut f = Flow::default();
        f.observe(
            Offer::read(&sample(), &source(i64::MAX as u64), &p),
            Some(&p),
        );
        assert!(sent(
            &f.request().unwrap(),
            "request_remove_source",
            &json!(i64::MAX)
        ));
    }
    #[test]
    fn removal_rejects_malformed_capabilities() {
        for value in [
            Value::Null,
            json!(""),
            json!(false),
            json!([]),
            json!("a".repeat(31)),
            json!("a".repeat(33)),
            json!("A".repeat(32)),
            json!("g".repeat(32)),
        ] {
            let mut f = start();
            let mut p = pages();
            p["remove_source_token"] = value;
            assert!(observe(&mut f, &p).is_empty());
            assert!(matches!(f.intent, Intent::Idle) && !f.available());
            assert!(observe(&mut f, &reply(1)).iter().all(|r| sent(
                r,
                "cancel_remove_source",
                &reply(1)["remove_source_token"]
            )));
            assert!(matches!(f.intent, Intent::Idle));
        }
    }
    #[test]
    fn removal_explicit_once_only() {
        let mut f = start();
        let p = reply(1);
        assert!(f.decide("1", true).is_none());
        assert!(observe(&mut f, &p).is_empty());
        assert!(matches!(f.intent, Intent::Prompt(_)));
        assert!(f.decide("1", true).is_none());
        f.armed = true;
        assert!(observe(&mut f, &p).is_empty());
        assert!(f.decide("2", true).is_none());
        assert!(sent(
            &f.decide("1", true).unwrap(),
            "confirm_remove_source",
            &p["remove_source_token"]
        ));
        assert!(f.decide("1", true).is_none());
        assert!(observe(&mut f, &p).is_empty());
        assert!(matches!(f.intent, Intent::Idle));
    }
    #[test]
    fn removal_cancel_restart_and_late_reply() {
        let p = reply(2);
        for mut f in [Flow::default(), start()] {
            assert!(f.finish(false).is_none());
            assert!(observe(&mut f, &pages()).is_empty());
            if f.generation != 0 {
                assert!(f.request().is_none());
            }
            let sent_once = observe(&mut f, &p);
            assert!(
                sent_once.len() == 1
                    && sent(
                        &sent_once[0],
                        "cancel_remove_source",
                        &p["remove_source_token"]
                    )
            );
            assert!(observe(&mut f, &p).is_empty());
            assert!(observe(&mut f, &pages()).is_empty());
            assert!(f.request().is_some());
            assert!(observe(&mut f, &p).is_empty());
            assert!(matches!(f.intent, Intent::Idle));
        }
    }
    #[test]
    fn removal_revokes_changed_or_missing_prompt() {
        for change in 0..8 {
            let mut f = start();
            let p = reply(1);
            observe(&mut f, &p);
            f.armed = true;
            let mut next = Offer::read(&sample(), &source(17), &p).unwrap();
            let mut data = p.clone();
            match change {
                0=>next.disabled=true,
                1=>next.source=source(18),
                2=>next.selected=Some("other".into()),
                3=>next.card=Some(("1".into(),String::new(),String::new())),
                4=>data=pages(),
                5=>data=reply(2),
                6=>next.source=serde_json::from_value(json!({"id":17,"position":2,"count":2,"host":"second.example","action":"refresh"})).unwrap(),
                _=>{}
            }
            let out = f.observe((change != 7).then_some(next), Some(&data));
            assert!(sent(
                &out[0],
                "cancel_remove_source",
                &p["remove_source_token"]
            ));
            if change == 5 {
                assert!(sent(
                    &out[1],
                    "cancel_remove_source",
                    &data["remove_source_token"]
                ));
            }
            assert!(matches!(f.intent, Intent::Idle));
            assert!(f.decide("1", true).is_none());
        }
    }
    #[test]
    fn removal_does_not_rebind_old_callbacks() {
        let mut f = start();
        let p = reply(1);
        observe(&mut f, &p);
        assert!(sent(
            &f.decide("1", false).unwrap(),
            "cancel_remove_source",
            &p["remove_source_token"]
        ));
        observe(&mut f, &pages());
        assert!(f.request().is_some());
        observe(&mut f, &reply(2));
        f.armed = true;
        assert!(f.decide("1", true).is_none());
        assert!(sent(
            &f.decide("2", true).unwrap(),
            "confirm_remove_source",
            &reply(2)["remove_source_token"]
        ));
    }
}
