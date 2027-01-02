//! Presentation of a committed subscription. Never infer facts from the active
//! plan, current server, or unrelated rows in the library.
use crate::{
    catalog::SubscriptionSummary,
    client::quota_size,
    view::{AdditionNotice, Lang},
};

#[derive(Default)]
pub(super) struct Presentation {
    pub facts: Vec<(String, String)>,
    pub enabled: Vec<String>,
}

fn singular(n: u32) -> bool {
    n % 10 == 1 && n % 100 != 11
}

pub(super) fn servers(n: u32, lang: Lang) -> String {
    let noun = match lang {
        Lang::En if n == 1 => "server",
        Lang::En => "servers",
        Lang::Ru if singular(n) => "сервер",
        Lang::Ru if (2..=4).contains(&(n % 10)) && !(12..=14).contains(&(n % 100)) => "сервера",
        Lang::Ru => "серверов",
    };
    format!("{n} {noun}")
}

pub(crate) fn added_notice(notice: AdditionNotice, lang: Lang) -> String {
    match notice {
        AdditionNotice::Subscription(n) => {
            let added = lang.tr("Подписка добавлена", "Subscription added");
            format!("{added}: {}", servers(n, lang))
        }
        AdditionNotice::Personal(n) => {
            let added = lang.tr(
                if singular(n) {
                    "Добавлен"
                } else {
                    "Добавлено"
                },
                "Added",
            );
            format!("{added} {}", servers(n, lang))
        }
    }
}

pub(super) fn present(result: &SubscriptionSummary, lang: Lang) -> Presentation {
    let tr = |ru, en| lang.tr(ru, en);
    let mut rows = Presentation::default();
    let mut fact = |key: &str, value| rows.facts.push((key.to_owned(), value));
    if let Some(host) = &result.host {
        fact(tr("Подписка", "Subscription"), host.clone());
    }
    let count = servers(result.servers, lang);
    let counts = match (result.countries, lang) {
        (None, _) => count,
        (Some(1), Lang::En) => format!("{count} in 1 country"),
        (Some(n), Lang::En) => format!("{count} in {n} countries"),
        (Some(n), Lang::Ru) if singular(n) => format!("{count} в {n} стране"),
        (Some(n), Lang::Ru) => format!("{count} в {n} странах"),
    };
    fact(tr("Серверы", "Servers"), counts);
    if let (Some(used), Some(total)) = (result.used, result.total) {
        let traffic = if total == 0 {
            tr("Без ограничений", "Unlimited").to_owned()
        } else {
            let left = quota_size(total.saturating_sub(used), lang);
            match lang {
                Lang::Ru => format!("Осталось {left}"),
                Lang::En => format!("{left} left"),
            }
        };
        fact(tr("Трафик", "Traffic"), traffic);
    }
    if let Some(time) = &result.expires {
        fact(tr("Срок действия", "Expiry"), format!("{time} UTC"));
    }
    if result.auto {
        rows.enabled.push(
            tr(
                "«Авто»: лучший сервер выбирается сам",
                "«Auto»: the best server is chosen by itself",
            )
            .to_owned(),
        );
    }
    if let Some(hours) = result.refresh_hours {
        let label = tr("Обновление подписки", "Subscription updates");
        let interval = match (hours, lang) {
            (24, _) => tr("ежедневно", "daily").to_owned(),
            (n, Lang::Ru) if singular(n) => format!("каждый {n} ч"),
            (n, Lang::Ru) => format!("каждые {n} ч"),
            (n, Lang::En) => format!("every {n} h"),
        };
        rows.enabled.push(format!("{label}: {interval}"));
    }
    rows
}

#[cfg(test)]
mod tests {
    use super::*;
    use Lang::{En, Ru};

    fn added(servers: u32) -> SubscriptionSummary {
        SubscriptionSummary {
            generation: 7,
            sole: true,
            host: None,
            servers,
            countries: None,
            used: None,
            total: None,
            expires: None,
            auto: false,
            refresh_hours: None,
        }
    }

    #[test]
    fn only_committed_group_facts_and_enabled_settings() {
        let result = SubscriptionSummary {
            host: Some("provider.example".into()),
            countries: Some(2),
            used: Some(3072),
            total: Some(4096),
            expires: Some("2030-01-02 03:04".into()),
            auto: true,
            refresh_hours: Some(3),
            ..added(2)
        };
        let en = present(&result, En);
        assert_eq!(
            en.facts,
            [
                ("Subscription".into(), "provider.example".into()),
                ("Servers".into(), "2 servers in 2 countries".into()),
                ("Traffic".into(), "1 KB left".into()),
                ("Expiry".into(), "2030-01-02 03:04 UTC".into()),
            ]
        );
        assert_eq!(
            en.enabled,
            [
                "«Auto»: the best server is chosen by itself",
                "Subscription updates: every 3 h"
            ]
        );
        let ru = present(&result, Ru);
        assert_eq!(
            ru.facts,
            [
                ("Подписка".into(), "provider.example".into()),
                ("Серверы".into(), "2 сервера в 2 странах".into()),
                ("Трафик".into(), "Осталось 1 КБ".into()),
                ("Срок действия".into(), "2030-01-02 03:04 UTC".into()),
            ]
        );
        assert_eq!(
            ru.enabled,
            [
                "«Авто»: лучший сервер выбирается сам",
                "Обновление подписки: каждые 3 ч"
            ]
        );
    }

    #[test]
    fn unknowns_leave_no_placeholders_or_promises() {
        let result = added(1);
        for (lang, label, value) in [(En, "Servers", "1 server"), (Ru, "Серверы", "1 сервер")]
        {
            let rows = present(&result, lang);
            assert_eq!(rows.facts, [(label.to_owned(), value.to_owned())]);
            assert!(rows.enabled.is_empty());
        }
    }

    #[test]
    fn inflects_country_and_server_counts_independently() {
        for (n, countries, text) in [
            (1, 1, "1 сервер в 1 стране"),
            (11, 11, "11 серверов в 11 странах"),
            (12, 1, "12 серверов в 1 стране"),
            (14, 2, "14 серверов в 2 странах"),
            (21, 11, "21 сервер в 11 странах"),
            (22, 21, "22 сервера в 21 стране"),
            (111, 101, "111 серверов в 101 стране"),
            (124, 111, "124 сервера в 111 странах"),
        ] {
            let mut result = added(n);
            result.countries = Some(countries);
            assert_eq!(present(&result, Ru).facts[0].1, text);
        }
        let mut result = added(1);
        result.countries = Some(1);
        assert_eq!(present(&result, En).facts[0].1, "1 server in 1 country");
    }

    #[test]
    fn addition_notices_distinguish_personal_and_subscription_counts() {
        use AdditionNotice::{Personal, Subscription};
        assert_eq!(
            added_notice(Subscription(1), En),
            "Subscription added: 1 server"
        );
        assert_eq!(
            added_notice(Subscription(21), En),
            "Subscription added: 21 servers"
        );
        assert_eq!(
            added_notice(Subscription(21), Ru),
            "Подписка добавлена: 21 сервер"
        );
        assert_eq!(
            added_notice(Subscription(114), Ru),
            "Подписка добавлена: 114 серверов"
        );
        assert_eq!(added_notice(Personal(1), En), "Added 1 server");
        assert_eq!(added_notice(Personal(2), En), "Added 2 servers");
        for (n, expected) in [
            (1, "Добавлен 1 сервер"),
            (2, "Добавлено 2 сервера"),
            (5, "Добавлено 5 серверов"),
            (11, "Добавлено 11 серверов"),
            (14, "Добавлено 14 серверов"),
            (21, "Добавлен 21 сервер"),
            (22, "Добавлено 22 сервера"),
            (111, "Добавлено 111 серверов"),
        ] {
            assert_eq!(added_notice(Personal(n), Ru), expected);
        }
    }

    #[test]
    fn quota_is_distinct_from_unknown_or_expiry_only() {
        let mut result = added(2);
        result.expires = Some("2000-01-01 00:01".into());
        let expiry = present(&result, En);
        assert_eq!(expiry.facts.len(), 2);
        assert_eq!(expiry.facts[1].1, "2000-01-01 00:01 UTC");
        result.expires = None;
        result.used = Some(0);
        result.total = Some(0);
        assert_eq!(present(&result, En).facts[1].1, "Unlimited");
        assert_eq!(present(&result, Ru).facts[1].1, "Без ограничений");
        result.total = Some(1536);
        assert_eq!(present(&result, Ru).facts[1].1, "Осталось 1,5 КБ");
        result.used = Some(u64::MAX);
        assert_eq!(present(&result, En).facts[1].1, "0 KB left");
    }

    #[test]
    fn independent_settings_and_daily_interval() {
        let mut result = added(1);
        result.refresh_hours = Some(24);
        assert_eq!(
            present(&result, En).enabled,
            ["Subscription updates: daily"]
        );
        assert_eq!(
            present(&result, Ru).enabled,
            ["Обновление подписки: ежедневно"]
        );
        result.refresh_hours = Some(1);
        assert_eq!(
            present(&result, Ru).enabled,
            ["Обновление подписки: каждый 1 ч"]
        );
        result.refresh_hours = None;
        result.auto = true;
        assert_eq!(
            present(&result, En).enabled,
            ["«Auto»: the best server is chosen by itself"]
        );
    }

    #[test]
    fn longest_provider_and_largest_group_are_not_truncated() {
        let host = "W".repeat(255);
        let result = SubscriptionSummary {
            host: Some(host.clone()),
            countries: Some(676),
            refresh_hours: Some(8784),
            ..added(32768)
        };
        for (lang, expected) in [
            (En, "32768 servers in 676 countries"),
            (Ru, "32768 серверов в 676 странах"),
        ] {
            let rows = present(&result, lang);
            assert_eq!(rows.facts[0].1, host);
            assert_eq!(rows.facts[1].1, expected);
            assert!(rows.enabled[0].contains("8784"));
        }
    }
}
