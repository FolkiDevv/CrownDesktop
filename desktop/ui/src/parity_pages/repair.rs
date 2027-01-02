//! Present the shared repair plan in Qt order. Only translate known keys.
//! Raw findings, provider text, addresses and core errors never become labels.
use serde_json::Value;
use slint::SharedString;

pub(super) const SUBSCRIPTION_STATUS: usize = 8 * 3;
pub(super) const PATH_STATUS: usize = 11 * 3;

const STEPS: [(&str, &str, &str); 13] = [
    ("internet", "Интернет без VPN", "Internet without VPN"),
    (
        "whitelists",
        "Белые списки в сети",
        "Whitelists in the network",
    ),
    ("clock", "Время на компьютере", "Time on the computer"),
    (
        "other_vpn",
        "Другие VPN и прокси-клиенты",
        "Other VPNs and proxy clients",
    ),
    ("service", "Служба TUN", "TUN service"),
    (
        "proxy_port",
        "Системный прокси и порт",
        "System proxy and port",
    ),
    ("firewall", "Брандмауэр", "Firewall"),
    ("dns_direct", "DNS напрямую", "Direct DNS"),
    ("subscription", "Подписка", "Subscription"),
    ("servers", "Доступность серверов", "Server availability"),
    ("dns_vpn", "DNS через VPN", "DNS through VPN"),
    ("sites_vpn", "Сайты через VPN", "Sites through VPN"),
    (
        "ru_direct",
        "Российские сайты напрямую",
        "Russian sites without VPN",
    ),
];

fn tr(ru: bool, a: &'static str, b: &'static str) -> &'static str {
    if ru { a } else { b }
}

fn explain(ru: bool, key: &str, status: &str, check: &Value) -> String {
    let t = |a, b| tr(ru, a, b);
    let mut messages = vec![];
    if let Some(findings) = check["findings"].as_array() {
        for f in findings {
            let item = match f.as_str().unwrap_or_default() {
                "subscription_expired" => t("Срок подписки истёк.", "A subscription has expired."),
                "subscription_empty" => {
                    t("В подписке нет серверов.", "A subscription has no servers.")
                }
                "traffic_exhausted" => t("Трафик закончился.", "Traffic quota used up."),
                "subscription_ends_soon" => t(
                    "Подписка заканчивается в ближайшие три дня.",
                    "A subscription expires within three days.",
                ),
                "traffic_low" => t("Осталось мало трафика.", "Traffic quota is running low."),
                "other_tun" | "other_vpn" => t("Обнаружен другой VPN.", "Another VPN is active."),
                "other_client" => t(
                    "Работает другой прокси-клиент.",
                    "Another proxy client is running.",
                ),
                "port_busy" => t("Порт Crown занят.", "Crown’s port is in use."),
                "foreign_proxy" => t(
                    "Прокси настроен на другую программу.",
                    "Another app controls the system proxy.",
                ),
                "stale_proxy" => t(
                    "Системный прокси указывает на неактивный порт.",
                    "The system proxy points to an inactive port.",
                ),
                "firewall_block" => t("Правило блокирует Crown.", "A firewall rule blocks Crown."),
                _ => continue,
            };
            messages.push(item);
        }
    }
    if !messages.is_empty() && matches!(status, "warn" | "fail") {
        return messages.join(" ");
    }
    match status {
        "running" => t("Проверяем…", "Checking…"),
        "skipped" => match check["skip"].as_str().unwrap_or_default() {
            "vpn_off" => t("Не проверено. VPN выключен.", "Not checked. VPN is off."),
            "no_subscription" => t("Нет активных подписок.", "No enabled subscriptions."),
            "unsupported_os" => t(
                "Проверка недоступна на этой системе.",
                "Check unavailable on this system.",
            ),
            "timed_out" => t("Не проверено. Время истекло.", "Not checked. Timed out."),
            "stopped" => t("Проверка остановлена.", "Check stopped."),
            "not_applicable" if key == "service" => t(
                "Для выбранного способа подключения не требуется.",
                "Not needed for the selected connection method.",
            ),
            "not_applicable" if key == "proxy_port" => t(
                "Чтобы проверить свободный порт, отключите VPN.",
                "Disconnect to check for a free port.",
            ),
            "not_applicable" if key == "sites_vpn" => t(
                "Проверка подключения отключена.",
                "Connection checks are disabled.",
            ),
            "not_applicable" => t(
                "Проверка недоступна в этом режиме.",
                "Check unavailable in this mode.",
            ),
            _ => t("Не удалось проверить.", "Could not check."),
        },
        "ok" => match key {
            "subscription" => t(
                "В сохранённых данных проблем не найдено.",
                "No issue found in saved subscription data.",
            ),
            "sites_vpn" => {
                if let Some(ms) = check["latency"].as_u64() {
                    return format!(
                        "{} {ms} {}",
                        t(
                            "Ответ через выбранное подключение за",
                            "Selected connection responded in"
                        ),
                        t("мс", "ms")
                    );
                } else {
                    t("Нет измерения.", "No measurement.")
                }
            }
            "proxy_port" => t("Локальный порт свободен.", "The local port is free."),
            _ => t("Проблем не найдено.", "No issues found."),
        },
        "warn" => t(
            "Часть данных недоступна.",
            "Some information was unavailable.",
        ),
        "fail" if key == "sites_vpn" => t(
            "Не получен ответ через выбранное подключение. Повторите проверку.",
            "No response through the selected connection. Check again.",
        ),
        "fail" => t("Найдена проблема.", "Problem found."),
        "fixed" => t("Порт изменён и проверен.", "Port changed and verified."),
        _ => "",
    }
    .into()
}

// Each row occupies three consecutive strings on PagesBridge: mark,
// localized title and explanation. The log reads only the mark.
pub(super) fn project(data: &Value, ru: bool, stage: &str) -> (Vec<SharedString>, SharedString) {
    let t = |a, b| tr(ru, a, b);
    let current = data["current"].as_str();
    let mut lines = Vec::with_capacity(STEPS.len() * 3);
    let mut summary = "";
    for (key, russian, english) in STEPS {
        let v = &data["checks"][key];
        let title = t(russian, english);
        let status = if current == Some(key) && stage != "stopping" {
            summary = title;
            "running"
        } else {
            match super::result(v["status"].as_str().unwrap_or_default()) {
                "-" => "",
                s => s,
            }
        };
        lines.extend([
            SharedString::from(status),
            title.into(),
            explain(ru, key, status, v).into(),
        ]);
    }
    let checks = &data["checks"];
    if matches!(stage, "unknown" | "clear") {
        summary = if checks["subscription"]["status"] == "fail" {
            t(
                "Проверьте срок, трафик и серверы подписки в разделе «Серверы».",
                "Review the subscription expiry, quota and server list in Servers.",
            )
        } else if checks["sites_vpn"]["status"] == "fail" {
            t(
                "Контрольный адрес не ответил через выбранное подключение. Повторите проверку или выберите другой сервер.",
                "The health check did not receive a response through the selected connection. Check again or choose another server.",
            )
        } else if stage == "clear" {
            t(
                "В выполненных проверках проблем не найдено. Часть проверок недоступна.",
                "No issues found in completed checks. Some checks were unavailable.",
            )
        } else {
            t(
                "Причина неясна. Посмотрите результаты проверок и отчёт.",
                "Cause unknown. Review the checks and report.",
            )
        };
    } else if stage.is_empty() {
        summary = if data["probe"] == true {
            t(
                "Проверим устройство и выбранное подключение, не меняя настроек.",
                "Checks this device and the selected connection without changing settings.",
            )
        } else if data["live"] == true {
            t(
                "Проверим устройство и сохранённые подписки. Проверка подключения отключена.",
                "Checks this device and saved subscriptions. Connection checks are disabled.",
            )
        } else {
            t(
                "Проверим устройство и сохранённые подписки, не включая VPN.",
                "Checks this device and saved subscriptions without starting the VPN.",
            )
        };
    }
    (lines, summary.into())
}

#[cfg(test)]
mod tests {
    use super::*;
    use serde_json::json;

    #[test]
    fn only_display_known_evidence() {
        let data = json!({
            "current":"sites_vpn",
            "checks":{
                "other_vpn":{"status":"fail","findings":["other_tun","private"]},
                "internet":{"status":"skipped","skip":"not_applicable"},
                "subscription":{"status":"warn","findings":["traffic_low","subscription_ends_soon"]},
                "servers":{"status":"private"},
                "sites_vpn":{"status":"ok","latency":58,"note":"private"}
            }
        });
        let (rows, summary) = project(&data, false, "checking");
        assert_eq!(rows.len(), 39);
        assert!(rows.iter().all(|s| !s.contains("private")));
        assert_eq!(rows[0], "skipped");
        assert_eq!(rows[9], "fail");
        assert!(rows[26].contains("three days") && rows[26].contains("low"));
        assert_eq!(rows[27], "");
        assert_eq!(rows[PATH_STATUS], "running");
        assert_eq!(rows[SUBSCRIPTION_STATUS], "warn");
        assert_eq!(summary, "Sites through VPN");
        let mut complete = data;
        complete["current"] = Value::Null;
        let (rows, summary) = project(&complete, true, "clear");
        assert!(rows[35].contains("58 мс"));
        assert!(summary.contains("Часть проверок недоступна"));
    }

    #[test]
    fn incomplete_path_never_claims_an_outage() {
        let mut data = json!({"checks":{"sites_vpn":{"status":"fail"}}});
        let (rows, summary) = project(&data, false, "unknown");
        assert!(summary.contains("selected connection"));
        assert!(rows[35].contains("No response"));
        data["checks"]["sites_vpn"] = json!({"status":"skipped","skip":"vpn_off"});
        let (rows, summary) = project(&data, false, "clear");
        assert!(rows[35].contains("VPN is off"));
        assert!(summary.contains("Some checks were unavailable"));
    }
}
