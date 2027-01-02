//! The offer belongs to the current stream header. Slint gets a local editor
//! generation and placeholder metadata, never the owner's token or stored UA.
use crate::{
    catalog::Source,
    link::Request,
    protocol::{Action, Phase, State},
    ui::{CrownWindow, PagesBridge},
};
use serde::Deserialize;
use serde_json::{Value, json};
use slint::ComponentHandle;
use std::{cell::RefCell, collections::HashSet, rc::Rc};

#[derive(Deserialize, PartialEq, Eq)]
#[serde(deny_unknown_fields)]
struct Settings {
    token: String,
    custom_agent: bool,
    interval_hours: u16,
    provider_hours: u16,
}

#[derive(PartialEq, Eq)]
struct Offer {
    source: u64,
    global: u64,
    settings: Settings,
}

fn token_valid(token: &str) -> bool {
    token.len() == 32
        && token
            .bytes()
            .all(|b| b.is_ascii_hexdigit() && !b.is_ascii_uppercase())
}

impl Offer {
    // Background refresh is a global switch even with an explicit interval.
    fn inherited(&self) -> i32 {
        if self.global == 0 || self.settings.provider_hours == 0 {
            self.global as i32
        } else {
            self.settings.provider_hours.into()
        }
    }

    fn read(state: &State, source: &Source, pages: &Value) -> Option<Self> {
        if !matches!(state.phase, Phase::Ready | Phase::Failed | Phase::Empty)
            || !source.parameter_view(state)
            || pages.get("source_id")?.as_u64()? != source.id
            || pages.get("disabled")?.as_bool()?
            || pages.get("remove_source_token").is_some()
        {
            return None;
        }
        let global = pages.get("refresh_hours")?.as_u64()?;
        let settings: Settings =
            serde_json::from_value(pages.get("source_parameters")?.clone()).ok()?;
        (matches!(global, 0 | 1 | 6 | 12 | 24)
            && token_valid(&settings.token)
            && settings.interval_hours <= 8760
            && settings.provider_hours <= 8784)
            .then_some(Self {
                source: source.id,
                global,
                settings,
            })
    }
}

fn interval(s: &str) -> Option<u16> {
    if !s.bytes().all(|c| c.is_ascii_digit()) {
        return None;
    }
    s.parse().ok().filter(|n| *n <= 8760)
}

fn valid_agent(s: &str) -> bool {
    (1..=999).contains(&s.len())
        && !s.starts_with(' ')
        && !s.ends_with(' ')
        && s.bytes().all(|b| (0x20..=0x7e).contains(&b))
}

#[derive(Deserialize)]
#[serde(deny_unknown_fields)]
struct Reply {
    token: String,
    status: Status,
}

#[derive(Deserialize, PartialEq, Eq, Clone, Copy)]
#[serde(rename_all = "lowercase")]
enum Status {
    Saving,
    Saved,
    Failed,
}

#[derive(Default)]
struct Flow {
    offer: Option<Offer>,
    generation: u64,
    editing: bool,
    pending: Option<String>,
    spent: HashSet<String>,
    status: Option<Status>,
    source: Option<u64>,
}

impl Flow {
    fn observe(&mut self, next: Option<Offer>, pages: &Value) {
        // The owner drops the offer while saving and rotates both IDs on
        // success. Consume the receipt before invalidating the old view.
        let reply = pages
            .get("source_parameters_result")
            .and_then(|v| serde_json::from_value::<Reply>(v.clone()).ok())
            .filter(|reply| self.pending.as_ref() == Some(&reply.token));
        let next = next.filter(|o| !self.spent.contains(&o.settings.token));
        let source = pages.get("source_id").and_then(Value::as_u64);
        let same_source = self.source == source && source.is_some();
        self.source = source;
        if let Some(reply) = reply {
            self.status = Some(reply.status);
            if reply.status == Status::Saving {
                self.offer = None;
                return;
            }
            self.pending = None;
        } else if same_source && self.pending.is_some() && next.is_none() {
            // A repaint or a delayed acknowledgement is not a failure.
            return;
        } else if !same_source || self.offer != next {
            self.status = None;
            self.pending = None;
        }
        if self.offer != next {
            self.editing = false;
        }
        self.offer = next;
    }

    fn dismiss(&mut self) {
        self.editing = false;
        self.offer = None;
        self.pending = None;
        self.status = None;
        self.source = None;
    }

    fn begin(&mut self) {
        if !self.editing
            && self.offer.is_some()
            && self.pending.is_none()
            && let Some(n) = self.generation.checked_add(1)
        {
            self.generation = n;
            self.editing = true;
            self.status = None;
        }
    }

    fn cancel(&mut self, generation: &str) -> bool {
        if !self.editing || generation != self.generation.to_string() {
            return false;
        }
        self.editing = false;
        true
    }

    fn save(&mut self, generation: &str, mode: &str, agent: &str, text: &str) -> Option<Request> {
        let settings = &self.offer.as_ref()?.settings;
        let hours = interval(text)?;
        let changed = match mode {
            "keep" => agent.is_empty() && hours != settings.interval_hours,
            "inherit" => agent.is_empty() && settings.custom_agent,
            "set" => valid_agent(agent),
            _ => false,
        };
        if !changed || !self.cancel(generation) {
            return None;
        }
        let token = self.offer.take()?.settings.token;
        self.spent.insert(token.clone());
        self.pending = Some(token.clone());
        self.status = Some(Status::Saving);
        Some(Request::Value(
            Action::Pages,
            json!({"save_source_parameters":{
                "token":token, "agent_mode":mode, "agent":agent, "interval_hours":hours
            }}),
        ))
    }
}

#[derive(Default)]
pub(crate) struct Parameters(RefCell<Flow>);

fn visible(w: &CrownWindow) -> bool {
    let b = w.global::<PagesBridge>();
    w.get_removal_visible()
        && !b.get_removal_waiting()
        && b.get_removal_session().is_empty()
        && !b.get_removal_guard()
}

impl Parameters {
    pub(crate) fn install(w: &CrownWindow, send: impl Fn(Request) + 'static) -> Rc<Self> {
        let this = Rc::new(Self::default());
        let b = w.global::<PagesBridge>();
        b.on_parse_interval(|s| interval(&s).map_or(-1, i32::from));
        b.on_valid_agent(|s| valid_agent(&s));
        let (me, weak) = (this.clone(), w.as_weak());
        b.on_edit_parameters(move || {
            if let Some(w) = weak.upgrade()
                && me.current(&w)
            {
                me.0.borrow_mut().begin();
                me.publish(&w, false);
            }
        });
        let (me, weak) = (this.clone(), w.as_weak());
        b.on_cancel_parameters(move |id| {
            let cancelled = me.0.borrow_mut().cancel(&id);
            if let Some(w) = weak.upgrade()
                && cancelled
            {
                me.publish(&w, true);
            }
        });
        let (me, weak) = (this.clone(), w.as_weak());
        b.on_dismiss_parameters(move || {
            if let Some(w) = weak.upgrade() {
                me.dismiss(&w);
            }
        });
        let (me, weak) = (this.clone(), w.as_weak());
        b.on_save_parameters(move |id, mode, agent, hours| {
            if let Some(w) = weak.upgrade()
                && me.current(&w)
            {
                let request = me.0.borrow_mut().save(&id, &mode, &agent, &hours);
                if let Some(request) = request {
                    me.publish(&w, false);
                    send(request);
                }
            }
        });
        this
    }

    fn current(&self, w: &CrownWindow) -> bool {
        let b = w.global::<PagesBridge>();
        visible(w)
            && !b.get_disabled()
            && w.get_source().can_refresh
            && self.0.borrow().offer.as_ref().is_some_and(|o| {
                b.get_source_id() == o.source.to_string() && b.get_hours() == o.global as i32
            })
    }

    pub(crate) fn dismiss(&self, w: &CrownWindow) {
        self.0.borrow_mut().dismiss();
        self.publish(w, false);
    }

    pub(crate) fn update(
        &self,
        w: &CrownWindow,
        state: Option<&State>,
        source: Option<&Source>,
        pages: Option<&Value>,
    ) {
        let Some(((state, source), pages)) = state.zip(source).zip(pages) else {
            return self.dismiss(w);
        };
        let b = w.global::<PagesBridge>();
        if !w.get_removal_visible()
            || b.get_removal_waiting()
            || !b.get_removal_session().is_empty()
        {
            return self.dismiss(w);
        }
        let next = Offer::read(state, source, pages).filter(|o| {
            w.get_source().can_refresh
                && b.get_source_id() == o.source.to_string()
                && b.get_hours() == o.global as i32
        });
        let mut flow = self.0.borrow_mut();
        let pending = flow.pending.is_some();
        flow.observe(next, pages);
        let focus = pending && flow.pending.is_none() && flow.status.is_some();
        drop(flow);
        self.publish(w, focus);
    }

    fn publish(&self, w: &CrownWindow, focus: bool) {
        let b = w.global::<PagesBridge>();
        let flow = self.0.borrow();
        let settings = flow.offer.as_ref().map(|o| &o.settings);
        if focus || settings.is_none() || flow.editing {
            b.set_parameter_return(focus && settings.is_some());
        }
        b.set_can_edit_parameters(settings.is_some());
        b.set_parameter_custom(settings.is_some_and(|s| s.custom_agent));
        b.set_parameter_hours(settings.map_or(0, |s| s.interval_hours.into()));
        b.set_parameter_inherited(flow.offer.as_ref().map_or(0, Offer::inherited));
        b.set_parameter_provider(settings.map_or(0, |s| s.provider_hours.into()));
        b.set_parameter_status(
            match flow.status {
                Some(Status::Saving) => "saving",
                Some(Status::Saved) => "saved",
                Some(Status::Failed) => "failed",
                None => "",
            }
            .into(),
        );
        b.set_parameter_session(if flow.editing {
            flow.generation.to_string().into()
        } else {
            Default::default()
        });
    }
}

#[cfg(test)]
mod tests;
