use super::*;
use crate::{catalog::Reader, protocol};

// The synthetic Go fixtures contain only a source, relevant pages fields or
// a standalone command. Put each input through the real v4 catalog reader.
macro_rules! fixture {
    ($file:literal) => {
        serde_json::from_str::<Value>(include_str!(concat!(
            "../../../schema/examples/source-parameters/",
            $file,
            ".json"
        )))
        .unwrap()
    };
}

fn packet(data: &Value) -> (State, Source) {
    let line = include_str!("../../../schema/examples/states.jsonl")
        .lines()
        .next()
        .unwrap();
    let state: Value = serde_json::from_str(line).unwrap();
    let mut raw = serde_json::to_vec(&json!({
        "version":4,"revision":1,"list":1,"count":0,"state":state,
        "source":data["source"],"pages":data["pages"]
    }))
    .unwrap();
    raw.push(b'\n');
    let mut reader = Reader::default();
    let (state, _) = reader
        .read(&mut raw.as_slice(), &mut vec![], |_| panic!())
        .unwrap()
        .unwrap();
    assert!(reader.inbox.pages.as_ref() == Some(&data["pages"]));
    (state, reader.inbox.source.unwrap())
}

fn observe(flow: &mut Flow, data: &Value) {
    let (state, source) = packet(data);
    let pages = &data["pages"];
    flow.observe(Offer::read(&state, &source, pages), pages);
}

fn opened() -> Flow {
    let mut f = Flow::default();
    observe(&mut f, &fixture!("01-inherited"));
    f.begin();
    assert!(f.editing);
    f
}

fn matches_command(request: Request, expected: Value) {
    let line = protocol::encode(&request.into_command(2)).unwrap();
    assert!(line.ends_with(b"\n"));
    assert!(serde_json::from_slice::<Value>(&line).unwrap() == expected);
}

#[test]
fn parameter_owner_round_trip() {
    let mut f = opened();
    matches_command(
        f.save("1", "set", "Replace/1", "6").unwrap(),
        fixture!("02-save"),
    );
    assert!(f.save("1", "set", "Replace/1", "6").is_none());
    observe(&mut f, &fixture!("03-saving"));
    assert!(f.offer.is_none() && f.pending.is_some() && f.status == Some(Status::Saving));
    observe(&mut f, &fixture!("04-saved"));
    assert!(f.pending.is_none() && f.status == Some(Status::Saved));
    let o = f.offer.as_ref().unwrap();
    assert!(o.settings.custom_agent && o.settings.interval_hours == 6 && o.source == 3);
    f.begin();
    matches_command(
        f.save("2", "inherit", "", "0").unwrap(),
        fixture!("05-inherit"),
    );
    observe(&mut f, &fixture!("06-inherited"));
    assert!(f.status == Some(Status::Saved));
    let o = f.offer.as_ref().unwrap();
    assert!(!o.settings.custom_agent && o.settings.interval_hours == 0 && o.source == 4);
    f.begin();
    let no_op = fixture!("07-no-op");
    let v = &no_op["value"]["save_source_parameters"];
    assert!(v["token"] == offer_token(&f));
    assert!(
        f.save(
            "3",
            v["agent_mode"].as_str().unwrap(),
            v["agent"].as_str().unwrap(),
            &v["interval_hours"].to_string()
        )
        .is_none()
    );
    // Go deliberately sent a no-op to force failure. The UI suppressed
    // that command, so the resulting unsolicited failure has no authority.
    observe(&mut f, &fixture!("08-failed"));
    assert!(f.status.is_none() && !f.editing);
}

fn offer_token(f: &Flow) -> &str {
    &f.offer.as_ref().unwrap().settings.token
}

#[test]
fn parameter_failure_requires_outstanding_token() {
    let mut f = Flow::default();
    observe(&mut f, &fixture!("06-inherited"));
    assert!(f.status.is_none());
    f.begin();
    assert!(f.save("1", "keep", "", "12").is_some());
    let mut reply = fixture!("06-inherited");
    for status in ["saved", "failed", "saving"] {
        reply["pages"]["source_parameters_result"]["status"] = json!(status);
        observe(&mut f, &reply);
        assert!(f.status == Some(Status::Saving) && f.pending.is_some());
    }
    let mut malformed = fixture!("08-failed");
    malformed["pages"]
        .as_object_mut()
        .unwrap()
        .remove("source_parameters");
    malformed["pages"]["source_parameters_result"]["extra"] = json!(false);
    observe(&mut f, &malformed);
    assert!(f.status == Some(Status::Saving));
    observe(&mut f, &fixture!("08-failed"));
    assert!(f.status == Some(Status::Failed) && f.pending.is_none() && f.offer.is_some());
    f.begin();
    assert!(f.editing && f.status.is_none());
}

#[test]
fn parameter_eligibility_and_strict_shape() {
    let fixture = fixture!("01-inherited");
    let (mut state, source) = packet(&fixture);
    let pages = &fixture["pages"];
    for field in ["token", "interval_hours", "provider_hours", "custom_agent"] {
        let mut bad = pages.clone();
        bad["source_parameters"]
            .as_object_mut()
            .unwrap()
            .remove(field);
        assert!(Offer::read(&state, &source, &bad).is_none());
    }
    for (field, v) in [
        ("token", json!("A".repeat(32))),
        ("token", json!("1".repeat(31))),
        ("token", json!("z".repeat(32))),
        ("custom_agent", json!("false")),
        ("agent", json!("unexpected")),
        ("interval_hours", json!(-1)),
        ("interval_hours", json!(8761)),
        ("interval_hours", json!(1.5)),
        ("provider_hours", json!(8785)),
        ("provider_hours", json!("6")),
    ] {
        let mut bad = pages.clone();
        bad["source_parameters"][field] = v;
        assert!(Offer::read(&state, &source, &bad).is_none());
    }
    for (field, v) in [
        ("source_parameters", Value::Null),
        ("disabled", json!(true)),
        ("disabled", Value::Null),
        ("source_id", json!(2)),
        ("source_id", json!("1")),
        ("source_id", json!(0)),
        ("refresh_hours", json!(13)),
        ("remove_source_token", json!("1".repeat(32))),
    ] {
        let mut bad = pages.clone();
        bad[field] = v;
        assert!(Offer::read(&state, &source, &bad).is_none());
    }
    for action in ["blocked", "running", "stopping"] {
        let mut blocked = fixture.clone();
        blocked["source"]["action"] = json!(action);
        assert!(Offer::read(&state, &packet(&blocked).1, pages).is_none());
    }
    state.visible = false;
    assert!(Offer::read(&state, &source, pages).is_none());
    state.visible = true;
    state.phase = Phase::Connecting;
    assert!(Offer::read(&state, &source, pages).is_none());
}

#[test]
fn parameter_inheritance_and_disabled_precedence() {
    for (global, provider, effective) in [
        (0, 0, 0),
        (0, 12, 0),
        (6, 0, 6),
        (6, 12, 12),
        (24, 8784, 8784),
    ] {
        let mut data = fixture!("01-inherited");
        data["pages"]["refresh_hours"] = json!(global);
        data["pages"]["source_parameters"]["provider_hours"] = json!(provider);
        data["pages"]["source_parameters"]["interval_hours"] = json!(8760);
        let mut f = Flow::default();
        observe(&mut f, &data);
        let o = f.offer.as_ref().unwrap();
        assert_eq!(o.inherited(), effective);
        assert_eq!(o.settings.interval_hours, 8760);
    }
}

#[test]
fn parameter_cancel_reopen_and_invalidation() {
    let mut f = opened();
    assert!(f.cancel("1") && f.pending.is_none() && f.spent.is_empty());
    f.begin();
    assert!(f.editing && !f.cancel("1") && f.save("1", "keep", "", "1").is_none());
    observe(&mut f, &fixture!("01-inherited"));
    assert!(f.editing);
    let mut changed = fixture!("01-inherited");
    changed["pages"]["refresh_hours"] = json!(6);
    observe(&mut f, &changed);
    assert!(!f.editing && f.save("2", "keep", "", "1").is_none());
    f.begin();
    observe(&mut f, &fixture!("03-saving"));
    assert!(!f.editing && f.status.is_none() && f.offer.is_none());
    observe(&mut f, &fixture!("04-saved"));
    f.begin();
    f.dismiss();
    assert!(!f.editing && f.offer.is_none() && f.save("4", "keep", "", "1").is_none());
    observe(&mut f, &fixture!("04-saved"));
    assert!(f.status.is_none());
}

#[test]
fn parameter_no_retry_after_dismiss_or_offer_change() {
    let mut f = opened();
    assert!(f.save("1", "keep", "", "1").is_some());
    f.dismiss();
    observe(&mut f, &fixture!("01-inherited"));
    f.begin();
    assert!(!f.editing);
    observe(&mut f, &fixture!("04-saved"));
    assert!(f.status.is_none());
    f.begin();
    assert!(f.save("2", "keep", "", "2").is_some());
    observe(&mut f, &fixture!("08-failed"));
    assert!(f.pending.is_none() && f.status.is_none());
    observe(&mut f, &fixture!("06-inherited"));
    assert!(f.status.is_none());
}

#[test]
fn parameter_field_boundaries_and_exact_keep() {
    for s in ["", "-1", "1.5", " 2", "2 ", "8761", "６", "+3", "65536"] {
        assert!(interval(s).is_none());
    }
    assert_eq!(interval("0"), Some(0));
    assert_eq!(interval("8760"), Some(8760));
    for s in [
        "",
        " test",
        "test ",
        "a\tb",
        "\n",
        "a\r",
        "x\u{7f}",
        "é",
        &"a".repeat(1000),
    ] {
        assert!(!valid_agent(s));
        assert!(opened().save("1", "set", s, "1").is_none());
    }
    assert!(valid_agent("! ~") && valid_agent(&"a".repeat(999)));
    let mut f = opened();
    for (mode, agent, hours) in [
        ("keep", "", "0"),
        ("inherit", "", "1"),
        ("keep", "x", "1"),
        ("other", "", "1"),
        ("set", "x", "-1"),
    ] {
        assert!(f.save("1", mode, agent, hours).is_none());
    }
    let token = offer_token(&f).to_owned();
    matches_command(
        f.save("1", "keep", "", "8760").unwrap(),
        json!({"action":"pages","id":2,"value":{
            "save_source_parameters":{"token":token,"agent_mode":"keep","agent":"","interval_hours":8760}
        }}),
    );
}
