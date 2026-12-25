#include "src/crown/telemetry/SnapshotLabels.h"

#include <initializer_list>
#include <utility>

namespace Crown::Telemetry::SnapshotLabels {
    namespace {
        const QString kSnapState = QStringLiteral("state, not a setting");
        const QString kSnapTime = QStringLiteral("a timestamp");
        const QString kSnapView = QStringLiteral("view state of a window");
        const QString kSnapId = QStringLiteral("an id");
        const QString kSnapHistory = QStringLiteral("typed history, may hold addresses");

        SnapshotRule snapSend(QJsonValue crownDefault = QJsonValue::Undefined) {
            SnapshotRule rule;
            rule.label = SnapshotLabel::Send;
            rule.crownDefault = std::move(crownDefault);
            return rule;
        }

        SnapshotRule snapSkip(const QString &why) {
            SnapshotRule rule;
            rule.label = SnapshotLabel::Skip;
            rule.why = why;
            return rule;
        }

        SnapshotRule snapMask(SnapshotMask mask, std::initializer_list<const char *> builtin = {}) {
            SnapshotRule rule;
            rule.label = SnapshotLabel::Mask;
            rule.mask = mask;
            for (const auto *value : builtin) rule.builtin.insert(QString::fromLatin1(value));
            return rule;
        }

        // Addresses of this machine: they say nothing about the person.
        const std::initializer_list<const char *> kSnapLocal = {"127.0.0.1", "0.0.0.0", "::1", "::", "localhost"};
    } // namespace

    const QHash<QString, SnapshotRule> &Throne() {
        static const QHash<QString, SnapshotRule> rules = {
            // general, view
            {"main_window_geometry", snapSkip(kSnapView)},
            {"log_level", snapSend()},
            {"test_url", snapMask(SnapshotMask::Address)},
            {"direct_test_url", snapMask(SnapshotMask::Address)},
            {"exit_country_lookup", snapSend()},
            {"exit_lookup_provider", snapSend()},
            {"service_check_disabled", snapSend()},
            {"url_test_timeout_ms", snapSend()},
            {"disable_tray", snapSend()},
            {"test_concurrent", snapSend()},
            {"current_group", snapSkip(kSnapView)},
            // multiplex, fragment, TLS tricks
            {"mux_protocol", snapSend()},
            {"mux_padding", snapSend()},
            {"mux_mode", snapSend()},
            {"mux_concurrency", snapSend()},
            {"mux_max_connections", snapSend()},
            {"mux_min_streams", snapSend()},
            {"mux_brutal", snapSend()},
            {"mux_brutal_up_mbps", snapSend()},
            {"mux_brutal_down_mbps", snapSend()},
            {"mux_default_on", snapSend()},
            {"fragment_implementation", snapSend()},
            {"fragment_default_on", snapSend()},
            {"fragment_size", snapSend()},
            {"fragment_sleep", snapSend()},
            {"tls_tricks_default_on", snapSend()},
            // The SNI to forge: a host name, only the host.
            {"tls_spoof", snapMask(SnapshotMask::Address)},
            {"tls_spoof_method", snapSend()},
            {"tls_spoof_default_on", snapSend()},
            {"h2_idle_timeout", snapSend()},
            {"h2_keep_alive_period", snapSend()},
            {"h2_stream_receive_window", snapSend()},
            {"h2_connection_receive_window", snapSend()},
            {"h2_max_concurrent_streams", snapSend()},
            {"quic_initial_packet_size", snapSend()},
            {"quic_disable_path_mtu_discovery", snapSend()},
            // appearance of the classic interface
            {"theme", snapSend()},
            {"language", snapSend()},
            {"font", snapSend()},
            {"font_size", snapSend()},
            {"mw_size", snapSkip(kSnapView)},
            {"routing_settings_size", snapSkip(kSnapView)},
            {"log_exclude_regex", snapMask(SnapshotMask::List)},
            {"start_minimal", snapSend()},
            {"max_log_line", snapSend()},
            {"log_font_family", snapSend()},
            {"log_font_size", snapSend()},
            {"log_file_level", snapSend()},
            {"splitter_state", snapSkip(kSnapView)},
            {"enable_stats", snapSend()},
            {"stats_tab", snapSkip(kSnapView)},
            {"traffic_graph_hidden", snapSkip(kSnapView)},
            {"traffic_graph_shown", snapSkip(kSnapView)},
            {"traffic_graph_hidden_dirs", snapSkip(kSnapView)},
            {"traffic_graph_seconds", snapSkip(kSnapView)},
            {"traffic_graph_smooth", snapSkip(kSnapView)},
            {"traffic_graph_extras", snapSkip(kSnapView)},
            {"connection_sort", snapSkip(kSnapView)},
            {"connection_sort_asc", snapSkip(kSnapView)},
            {"connection_column_widths", snapSkip(kSnapView)},
            {"traffic_stats_retention_days", snapSend()},
            {"disable_traffic_aggregation", snapSend()},
            // tests
            {"speed_test_mode", snapSend()},
            {"speed_test_timeout_ms", snapSend()},
            {"simple_dl_url", snapMask(SnapshotMask::Address)},
            {"compound_test_url", snapSend()},
            {"compound_test_remove_unavailable", snapSend()},
            {"compound_test_services", snapSend()},
            {"compound_test_speed", snapSend()},
            {"compound_test_service_ids", snapSend()},
            {"allow_beta_update", snapSend()},
            {"use_custom_icons", snapSend()},
            {"follow_status_in_taskbar", snapSend()},
            {"monochrome_tray_icon", snapSend()},
            {"skip_delete_confirmation", snapSend()},
            {"show_config_security", snapSend()},
            {"ui_animations", snapSend()},
            {"profile_table_style", snapSend()},
            {"last_filter_column", snapSkip(kSnapView)},
            {"profile_column_order", snapSkip(kSnapView)},
            {"url_scheme_mirror", snapSkip(kSnapState)},
            {"url_scheme_auto_register", snapSend()},
            {"file_assoc_mirror", snapSkip(kSnapState)},
            {"file_assoc_auto_register", snapSend()},
            // network
            {"net_use_proxy", snapSend()},
            {"net_insecure", snapSend()},
            {"reset_proxy_on_disable_sp", snapSend()},
            // subscriptions
            {"user_agent2", snapMask(SnapshotMask::Text)},
            {"sub_tls_version", snapSend()},
            {"sub_http_version", snapSend()},
            {"sub_auto_update", snapSend()},
            {"sub_respect_server_interval", snapSend()},
            {"sub_clear", snapSend()},
            {"sub_show_change_popup", snapSend()},
            {"sub_send_hwid", snapSend()},
            {"sub_custom_hwid_params", snapMask(SnapshotMask::Secret)},
            {"allow_stopping_active_profile", snapSend()},
            // security
            {"skip_cert", snapSend()},
            {"utlsFingerprint", snapSend()},
            {"tls_engine", snapSend()},
            {"disable_win_admin", snapSend()},
            {"use_mozilla_certs", snapSend()},
            {"kill_switch", snapSend()},
            // remote API
            {"remote_api_enable", snapSend()},
            {"remote_api_lan", snapSend()},
            {"remote_api_admin_lan", snapSend()},
            {"remote_api_port", snapSend()},
            {"remote_api_key", snapMask(SnapshotMask::Secret)},
            // CIDRs on one line, separated by commas or spaces: a line count would say nothing.
            {"remote_api_allow", snapMask(SnapshotMask::Text)},
            // WebDAV and this device. The WebDAV host is the user's own account (often named after them): only whether
            // it is set.
            {"webdav_server", snapMask(SnapshotMask::Text)},
            {"webdav_user", snapMask(SnapshotMask::Secret)},
            {"webdav_pass", snapMask(SnapshotMask::Secret)},
            {"webdav_path", snapMask(SnapshotMask::Text)},
            {"webdav_use_proxy", snapSend()},
            {"device_id", snapSkip(QStringLiteral("a device identifier"))},
            {"device_name", snapMask(SnapshotMask::Text)},
            {"sub_announce_seen", snapSkip(kSnapState)},
            // remember
            {"system_proxy_enabled", snapSkip(kSnapState)},
            {"tun_mode_enabled", snapSkip(kSnapState)},
            {"remember_id", snapSkip(QStringLiteral("an id; the snapshot's selected_kind describes the server"))},
            {"remember_enable", snapSend()},
            {"windows_set_admin", snapSend()},
            {"shortcuts", snapSkip(QStringLiteral("key bindings of the classic interface's lists"))},
            // routing and DNS
            {"current_route_id", snapSkip(QStringLiteral("an id; the snapshot's route describes the profile"))},
            {"route_auto_update", snapSend()},
            {"route_auto_update_last", snapSkip(kSnapTime)},
            {"remote_dns", snapMask(SnapshotMask::Dns)},
            {"remote_dns_disable_ipv6", snapSend()},
            {"direct_dns", snapMask(SnapshotMask::Dns, {"localhost", "local"})},
            {"direct_dns_disable_ipv6", snapSend()},
            {"remote_dns_history", snapSkip(kSnapHistory)},
            {"direct_dns_history", snapSkip(kSnapHistory)},
            {"dns_cache_capacity", snapSend()},
            {"dns_disable_cache", snapSend()},
            {"dns_disable_expire", snapSend()},
            {"dns_persist_cache", snapSend()},
            {"dns_reverse_mapping", snapSend()},
            {"enable_dns_routing", snapSend()},
            {"use_dns_object", snapSend()},
            {"dns_object", snapMask(SnapshotMask::Json)},
            {"dns_final_out", snapSend()},
            {"dns_optimistic", snapSend()},
            {"dns_optimistic_timeout", snapSend()},
            {"dns_query_timeout", snapSend()},
            {"dns_use_hosts", snapSend()},
            {"dns_predefined_enable", snapSend()},
            {"dns_predefined_rules", snapMask(SnapshotMask::List)},
            {"domain_strategy", snapSend()},
            {"outbound_domain_strategy", snapSend()},
            {"ruleset_mirror", snapSend()},
            // inbound
            {"disable_mixed_inbound", snapSend()},
            {"tun_local_proxy", snapSend()},
            {"inbound_address", snapMask(SnapshotMask::Address, kSnapLocal)},
            {"inbound_socks_port", snapSend()},
            {"random_inbound_port", snapSend()},
            {"custom_inbound", snapMask(SnapshotMask::Json)},
            {"proxy_scheme", snapMask(SnapshotMask::Text)},
            {"inbound_auth", snapSend()},
            {"inbound_user", snapMask(SnapshotMask::Secret)},
            {"inbound_pass", snapMask(SnapshotMask::Secret)},
            {"custom_route", snapMask(SnapshotMask::Json)},
            // The name of a routing set of the classic interface: the user's text, unless it is the built-in one.
            {"active_routing", snapMask(SnapshotMask::Text, {"Default"})},
            {"adblock_enable", snapSend()},
            // VPN
            {"fakedns", snapSend()},
            {"fakeip_disable_ipv6", snapSend()},
            {"enable_tun_routing", snapSend()},
            {"vpn_strict_route", snapSend()},
            {"vpn_auto_redirect", snapSend()},
            {"vpn_l3_bridge", snapSend()},
            {"vpn_mtu", snapSend()},
            {"disable_private_range_bypass", snapSend()},
            {"vpn_private_ranges", snapMask(SnapshotMask::List)},
            {"vpn_ipv6", snapSend()},
            {"vpn_tun_ipv4_cidr", snapSend()},
            {"vpn_tun_ipv6_cidr", snapSend()},
            {"disable_privilege_req", snapSend()},
            // NTP
            {"enable_ntp", snapSend()},
            {"ntp_server_address", snapMask(SnapshotMask::Address)},
            {"ntp_server_port", snapSend()},
            {"ntp_interval", snapSend()},
            {"ntp_outbound", snapSend()},
            {"exit_through", snapSend()},
            // WARP: the account (keys, addresses, the client id in reserved, the endpoint found for it) never leaves.
            {"warp_private_key", snapMask(SnapshotMask::Secret)},
            {"warp_public_key", snapMask(SnapshotMask::Secret)},
            {"warp_ifc_addrs", snapMask(SnapshotMask::List)},
            {"warp_ep", snapMask(SnapshotMask::Text)},
            {"warp_reserved", snapMask(SnapshotMask::Secret)},
            {"warp_tos_accepted", snapSend()},
            {"warp_mode", snapSend()},
            {"warp_amnezia_packets", snapMask(SnapshotMask::List)},
            {"warp_masque_private_key", snapMask(SnapshotMask::Secret)},
            {"warp_masque_peer_public_key", snapMask(SnapshotMask::Secret)},
            {"warp_masque_ep", snapMask(SnapshotMask::Text)},
            {"warp_masque_ifc_addrs", snapMask(SnapshotMask::List)},
            {"warp_masque_sni", snapMask(SnapshotMask::Address)},
            {"warp_masque_http_mode", snapSend()},
            {"warp_api_hosts", snapMask(SnapshotMask::List)},
            {"warp_api_tls_fragment", snapSend()},
            {"warp_api_tls_record_fragment", snapSend()},
            {"warp_api_tls_fragment_fallback_delay", snapSend()},
            {"warp_finder_node_filter", snapMask(SnapshotMask::Text)},
            // hotkeys
            {"hk_mw", snapSend()},
            {"hk_group", snapSend()},
            {"hk_route", snapSend()},
            {"hk_spmenu", snapSend()},
            {"hk_toggle", snapSend()},
            {"hk_startstop", snapSend()},
            {"hk_tun", snapSend()},
            // core
            {"core_box_clash_api", snapSend()},
            {"core_box_clash_listen_addr", snapMask(SnapshotMask::Address, kSnapLocal)},
            {"core_box_clash_api_secret", snapMask(SnapshotMask::Secret)},
            {"core_box_api_port", snapSend()},
            {"core_box_api_secret", snapMask(SnapshotMask::Secret)},
            {"core_box_underlying_dns", snapMask(SnapshotMask::Dns)},
            {"core_dns_in_port", snapSend()},
            {"core_dns_in_lan", snapSend()},
            // Xray
            {"xray_log_level", snapSend()},
            {"xray_mux_concurrency", snapSend()},
            {"xray_mux_max_connections", snapSend()},
            {"xray_mux_xudp_concurrency", snapSend()},
            {"xray_mux_xudp_proxy_udp443", snapSend()},
            {"xray_mux_default_on", snapSend()},
            {"xray_use_system_ca", snapSend()},
            {"xray_vless_preference", snapSend()},
            {"xray_geoip_url", snapMask(SnapshotMask::Address)},
            {"xray_geosite_url", snapMask(SnapshotMask::Address)},
            {"xray_geoip_url_history", snapSkip(kSnapHistory)},
            {"xray_geosite_url_history", snapSkip(kSnapHistory)},
            {"backup_parts", snapSend()},
            {"extra_core_paths", snapSkip(QStringLiteral("file paths, may hold the user's name"))},
            {"dial_bind_ifc_history", snapSkip(kSnapHistory)},
            {"dial_inet4_bind_history", snapSkip(kSnapHistory)},
            {"dial_inet6_bind_history", snapSkip(kSnapHistory)},
        };
        return rules;
    }

    const QHash<QString, SnapshotRule> &Crown() {
        static const QHash<QString, SnapshotRule> rules = {
            // TrafficModes::ModeKey: "auto", "smart", "whitelist" or "custom"; absent until the first start chose one.
            {"traffic_mode", snapSend()},
            // TrafficModes, autoselector/WarmCutoff.h: ids of the managed routing profiles and «Авто» selectors.
            {"managed_route_smart", snapSkip(kSnapId)},
            {"managed_route_whitelist", snapSkip(kSnapId)},
            {"managed_auto_selector", snapSkip(kSnapId)},
            {"managed_auto_whitelist_selector", snapSkip(kSnapId)},
            // AutoSelector::AutoMemory: whether «Авто» learns. What it learned is in a file of its own and never sent.
            {"auto_learning", snapSend(true)},
            // SmartRoute: where «Умный» was last fetched from, and when.
            {"smart_route_link", snapSkip(kSnapState)},
            {"smart_route_checked_at", snapSkip(kSnapTime)},
            // Routing::RoutingSettings (#163): the core's list of services as last answered, the switches the user moved
            // ("<service id>:<direction>", ids and directions only), «Свои правила» (paths of programs and domains: only
            // how many), and the digest of the content of «Умный» Crown wrote last.
            {"routing_services", snapSkip(kSnapState)},
            {"routing_service_choices", snapSend()},
            {"routing_own_rules", snapMask(SnapshotMask::List)},
            {"routing_smart_template", snapSkip(QStringLiteral("a digest of the routing profile"))},
            // SettingsPage::AdvancedModeKey; the snapshot's ui.advanced too.
            {"advanced_mode", snapSend(false)},
            // ConnectionMethod: "tun", "proxy" or "proxy_only".
            {"connection_method", snapSend(QStringLiteral("tun"))},
            // SimpleTheme: "light", "dark" or absent (the system's).
            {"theme", snapSend()},
            {"tray_hint_shown", snapSkip(kSnapState)},
            {"update_dismissed_version", snapSkip(kSnapState)},
            {"update_preview_chosen", snapSkip(kSnapState)},
            {"update_check_auto", snapSend(true)},
            {"update_wifi_download", snapSend(true)},
            // Importer: the digest of the clipboard last offered, and the ones declined.
            {"import_clipboard_seen", snapSkip(QStringLiteral("a digest of the clipboard"))},
            {"import_clipboard_declined", snapSkip(QStringLiteral("digests of the clipboard"))},
            // Subscriptions::NoticeBoard (#44): «Позже» and ✕ of each subscription's message.
            {"subscription_notices", snapSkip(kSnapState)},
            // Onboarding (#166): whether «Как подключаться?» and «Что идёт через VPN» were passed.
            {"onboarding_method_done", snapSkip(kSnapState)},
            {"onboarding_routing_done", snapSkip(kSnapState)},
        };
        return rules;
    }

    const QHash<QString, QString> &Remote() {
        static const QHash<QString, QString> keys = {
            {QStringLiteral("crown.traffic_mode"), QStringLiteral("traffic_mode")},
            {QStringLiteral("remote_dns"), QStringLiteral("remote_dns")},
            {QStringLiteral("direct_dns"), QStringLiteral("direct_dns")},
            {QStringLiteral("vpn_mtu"), QStringLiteral("mtu")},
            {QStringLiteral("vpn_ipv6"), QStringLiteral("vpn_ipv6")},
            {QStringLiteral("sub_auto_update"), QStringLiteral("sub_auto_update")},
        };
        return keys;
    }

    const SnapshotRule *ThroneRuleOf(const QString &key) {
        const auto &rules = Throne();
        const auto it = rules.constFind(key);
        return it == rules.cend() ? nullptr : &it.value();
    }

    const SnapshotRule *CrownRuleOf(const QString &key) {
        const auto &rules = Crown();
        const auto it = rules.constFind(key);
        return it == rules.cend() ? nullptr : &it.value();
    }

} // namespace Crown::Telemetry::SnapshotLabels
