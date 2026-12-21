// The Снимок настроек lets no secret, address or own text through, and every settings key has a label
// (FolkiDevv/CrownDesktop#104). The scenarios of Crown's SettingsSnapshotTest, SnapshotLabelsTest and SnapshotQueueTest
// that apply to the desktop. The values are recognisable on purpose: each test searches the whole snapshot for them.

#include <QJsonArray>
#include <QJsonDocument>
#include <QRegularExpression>
#include <QSet>
#include <QTemporaryDir>
#include <QtTest>

#include "include/database/SettingsSchema.h"
#include "include/database/SettingsValues.h"
#include "src/crown/telemetry/SettingsSnapshot.h"
#include "src/crown/telemetry/SnapshotLabels.h"
#include "src/crown/telemetry/SnapshotQueue.h"
#include "src/crown/telemetry/tests/SnapshotTest.h"

using namespace Crown::Telemetry;
namespace Snap = Crown::Telemetry::SettingsSnapshot;

namespace {
    const QString kOwnUrl = QStringLiteral("https://sub.crown.test/api/sub/OwnShortUuid42");

    Snap::Group ownGroup(const QJsonObject &options) {
        Snap::Group group;
        group.sub = *Snap::SubHash(kOwnUrl);
        group.options = options;
        return group;
    }

    // A profile with rules full of addresses: only counts and built-in rule-set names may leave.
    Snap::RouteInfo route(const QString &name, const QString &source) {
        Snap::RouteInfo info;
        info.name = name;
        info.source = source;
        info.defaultOutbound = QStringLiteral("proxy");
        Snap::RouteRuleInfo direct;
        direct.type = QStringLiteral("custom");
        direct.action = QStringLiteral("route");
        direct.outbound = QStringLiteral("direct");
        direct.matchers = {QStringLiteral("domain_suffix"), QStringLiteral("ip_cidr")};
        Snap::RouteRuleInfo sets;
        sets.type = QStringLiteral("custom");
        sets.action = QStringLiteral("route");
        sets.outbound = QStringLiteral("proxy");
        sets.matchers = {QStringLiteral("rule_set")};
        sets.ruleSets = {QStringLiteral("geosite-ru"), QStringLiteral("https://rules.private.example/secret-list.srs")};
        Snap::RouteRuleInfo reject;
        reject.type = QStringLiteral("simple_process_name_block");
        reject.action = QStringLiteral("reject");
        reject.outbound = QStringLiteral("block");
        reject.matchers = {QStringLiteral("process")};
        info.rules = {direct, sets, reject};
        return info;
    }

    Snap::Input input(const Configs::SettingsValues &values = {}, const QJsonObject &crown = {}) {
        Snap::Input in;
        in.throne = Snap::ThroneValues(values);
        in.crown = crown;
        in.groups = {ownGroup(QJsonObject{{"hwid", "OWN-HWID-777"},
                                          {"hwid_model", "Desktop-HWID-MODEL"},
                                          {"user_agent", "OwnAgentText/9"},
                                          {"name_filter", "NL"}})};
        in.builtinRuleSet = [](const QString &name) { return name == QLatin1String("geosite-ru"); };
        return in;
    }

    Snap::Built build(const Snap::Input &in) {
        const auto built = Snap::Build(in);
        if (!built) qFatal("the snapshot did not fit");
        return *built;
    }

    QString canonical(const QJsonValue &value) {
        if (value.isObject()) return QString::fromUtf8(Snap::Canonical(value.toObject()));
        if (value.isArray()) return QString::fromUtf8(QJsonDocument(value.toArray()).toJson(QJsonDocument::Compact));
        return QString::fromUtf8(QJsonDocument(QJsonArray{value}).toJson(QJsonDocument::Compact)).mid(1).chopped(1);
    }

    QJsonValue setting(const Snap::Built &built, const QString &key) {
        return built.content.value(QStringLiteral("settings")).toObject().value(key);
    }

    bool absent(const Snap::Built &built, const QStringList &traces) {
        bool ok = true;
        for (const auto &trace : traces) {
            if (QString::fromUtf8(built.canonical).contains(trace, Qt::CaseInsensitive)) {
                qWarning().noquote() << "leaked into the snapshot:" << trace;
                ok = false;
            }
        }
        return ok;
    }

    const QString kSet = QStringLiteral(R"({"set":true})");
    const QString kUnset = QStringLiteral(R"({"set":false})");
} // namespace

// ---- SnapshotLabelsTest

void SnapshotTest::everyThroneKeyHasALabel() {
    QStringList missing;
    for (const auto &key : Configs::SettingsSchema::Keys()) {
        if (SnapshotLabels::ThroneRuleOf(key.name) == nullptr) missing.append(key.name);
    }
    QVERIFY2(Configs::SettingsSchema::Keys().size() > 200, "SettingsSchema::Keys() lists Throne's keys");
    QVERIFY2(missing.isEmpty(), qPrintable("Throne keys without a snapshot label: " + missing.join(u", ")));
}

void SnapshotTest::noLabelOnAKeyThatDoesNotExist() {
    QStringList stale;
    for (auto it = SnapshotLabels::Throne().cbegin(); it != SnapshotLabels::Throne().cend(); ++it) {
        if (Configs::SettingsSchema::Find(it.key()) == nullptr) stale.append(it.key());
    }
    QVERIFY2(stale.isEmpty(), qPrintable("labels of keys SettingsSchema does not have: " + stale.join(u", ")));
}

void SnapshotTest::everyRuleIsComplete() {
    for (const auto *table : {&SnapshotLabels::Throne(), &SnapshotLabels::Crown()}) {
        for (auto it = table->cbegin(); it != table->cend(); ++it) {
            const auto &rule = it.value();
            if (rule.label == SnapshotLabel::Mask) QVERIFY2(rule.mask != SnapshotMask::None, qPrintable(it.key() + ": a masked key says how"));
            else QVERIFY2(rule.mask == SnapshotMask::None, qPrintable(it.key() + ": only masked keys have a mask"));
            if (rule.label == SnapshotLabel::Skip) QVERIFY2(!rule.why.isEmpty(), qPrintable(it.key() + ": a skipped key says why"));
        }
    }
}

void SnapshotTest::secretsAreNeverSent() {
    for (const char *key : {"webdav_pass", "webdav_user", "inbound_pass", "inbound_user", "core_box_api_secret",
                            "core_box_clash_api_secret", "warp_private_key", "warp_masque_private_key", "warp_reserved",
                            "sub_custom_hwid_params", "remote_api_key"}) {
        const auto *rule = SnapshotLabels::ThroneRuleOf(QString::fromLatin1(key));
        QVERIFY2(rule != nullptr && rule->label == SnapshotLabel::Mask && rule->mask == SnapshotMask::Secret, key);
    }
    for (const char *key : {"device_id", "remote_dns_history", "direct_dns_history", "extra_core_paths"}) {
        const auto *rule = SnapshotLabels::ThroneRuleOf(QString::fromLatin1(key));
        QVERIFY2(rule != nullptr && rule->label == SnapshotLabel::Skip, key);
    }
    // Every secret-looking key name is masked or skipped, never sent as it is.
    static const QRegularExpression secretName(QStringLiteral("_pass$|password|secret|private_key|api_key|_user$|hwid_params"));
    for (auto it = SnapshotLabels::Throne().cbegin(); it != SnapshotLabels::Throne().cend(); ++it) {
        if (!secretName.match(it.key()).hasMatch()) continue;
        QVERIFY2(it->label == SnapshotLabel::Skip || it->mask == SnapshotMask::Secret, qPrintable(it.key()));
    }
}

void SnapshotTest::anUnknownKeyHasNoRule() {
    QVERIFY(SnapshotLabels::ThroneRuleOf(QStringLiteral("some_key_from_a_future_version")) == nullptr);
    QVERIFY(SnapshotLabels::CrownRuleOf(QStringLiteral("some_key_from_a_future_version")) == nullptr);
}

// #105: the closed `remote` list. Every key is labelled; none is a forbidden one (no security, listeners or secrets).
void SnapshotTest::theRemoteListIsClosedAndHoldsNothingForbidden() {
    const auto &remote = SnapshotLabels::Remote();
    const QString prefix = QString::fromLatin1(SnapshotLabels::kCrownPrefix);
    for (auto it = remote.cbegin(); it != remote.cend(); ++it) {
        const bool crown = it.key().startsWith(prefix);
        const auto *rule = crown ? SnapshotLabels::CrownRuleOf(it.key().mid(prefix.size())) : SnapshotLabels::ThroneRuleOf(it.key());
        QVERIFY2(rule != nullptr && rule->label != SnapshotLabel::Skip, qPrintable(it.key()));
    }
    const QStringList values = remote.values();
    QCOMPARE(QSet<QString>(values.cbegin(), values.cend()),
             (QSet<QString>{"traffic_mode", "remote_dns", "direct_dns", "mtu", "vpn_ipv6", "sub_auto_update"}));
    static const QRegularExpression forbidden(
        QStringLiteral("insecure|skip|cert|secret|pass|inbound|listen|port|allow|external|control|auth|webdav|api|admin"),
        QRegularExpression::CaseInsensitiveOption);
    for (const auto &key : remote.keys()) QVERIFY2(!forbidden.match(key).hasMatch(), qPrintable(key));
}

// ---- SettingsSnapshotTest

void SnapshotTest::theWebDavPasswordIsOnlySet() {
    Configs::SettingsValues v;
    v.webdav_pass = "Hunter2-WebDAV-Secret";
    v.webdav_user = "alice.private.user";
    v.webdav_server = "https://alice:DavUrlPass@dav.private-host.example:8443/remote.php/dav/files";
    const auto built = build(input(v));
    // Crown's scenario «Задан пароль WebDAV»: {"set": true}, no length, no hash.
    QCOMPARE(canonical(setting(built, "webdav_pass")), kSet);
    QCOMPARE(canonical(setting(built, "webdav_user")), kSet);
    // The WebDAV host is the user's own account: only whether it is set.
    QCOMPARE(canonical(setting(built, "webdav_server")), kSet);
    QVERIFY(absent(built, {"Hunter2", "WebDAV-Secret", "alice", "DavUrlPass", "8443", "remote.php", "private-host"}));
}

void SnapshotTest::aCommaInsideAUrlNeverCutsIt() {
    Configs::SettingsValues v;
    v.remote_dns = "https://dns.example.org/dns-query?a=1,secret_token";
    v.direct_dns = "https://dnsuser:p,ass@dns2.example.org/q";
    v.test_latency_url = "https://probe.example.com/files/alice,secret_folder";
    const auto built = build(input(v));
    QCOMPARE(canonical(setting(built, "remote_dns")), QStringLiteral(R"({"host":"dns.example.org","scheme":"https"})"));
    // User info anywhere: only set.
    QCOMPARE(canonical(setting(built, "direct_dns")), kSet);
    QCOMPARE(canonical(setting(built, "test_url")), QStringLiteral(R"({"host":"probe.example.com","scheme":"https"})"));
    QVERIFY(absent(built, {"secret_token", "dnsuser", "ass@", "secret_folder", "alice"}));
}

void SnapshotTest::anAddressKeyWithAnyAtOrAnOddHostIsOnlySet() {
    Configs::SettingsValues v;
    // A password of digits and '/' that a URL parser reads as host:port/path.
    v.remote_dns = "https://Zq7alice:1234/Zq7a/Zq7b@dns-secret.example.test/q";
    v.direct_dns = "https://tok/en/x@dns.example, 1.1.1.1";
    v.test_latency_url = "https://me@mail.com:1234/abc@probe.example";
    v.xray_geoip_url = "https://cdn.jsdelivr.net/gh/Loyalsoldier/v2ray-rules-dat@release/geoip.dat";
    v.xray_geosite_url = QStringLiteral("https://\u212Aey.example/geosite.dat");
    const auto built = build(input(v));
    for (const char *key : {"remote_dns", "direct_dns", "test_url", "xray_geoip_url", "xray_geosite_url"}) {
        QCOMPARE(canonical(setting(built, key)), kSet);
    }
    QVERIFY(absent(built, {"Zq7alice", "Zq7a", "dns-secret", "tok/en", "mail.com", "rules-dat@"}));
    Configs::SettingsValues clean;
    clean.remote_dns = "https://dns.example:8443/dns-query?x=1#f";
    QCOMPARE(canonical(setting(build(input(clean)), "remote_dns")), QStringLiteral(R"({"host":"dns.example","scheme":"https"})"));
}

void SnapshotTest::dnsListsSplitLikeTheCore() {
    const auto dns = [](const QString &text) { return canonical(Snap::Address(text, true)); };
    QCOMPARE(dns("dns.google, one.one.one.one"), QStringLiteral(R"([{"host":"dns.google"},{"host":"one.one.one.one"}])"));
    QCOMPARE(dns("1.1.1.1:53, 8.8.8.8:53"), QStringLiteral(R"([{"host":"1.1.1.1"},{"host":"8.8.8.8"}])"));
    QCOMPARE(dns("tls://1.1.1.1, 8.8.8.8:53"), QStringLiteral(R"([{"host":"1.1.1.1","scheme":"tls"},{"host":"8.8.8.8"}])"));
    QCOMPARE(dns("1.1.1.1, local"), QStringLiteral(R"([{"host":"1.1.1.1"},{"host":"local"}])"));
    // A number after a URL path is part of it, not a host.
    QCOMPARE(dns("https://dns.example/q/1,42"), QStringLiteral(R"({"host":"dns.example","scheme":"https"})"));
    QCOMPARE(dns("1.1.1.1, 2606:4700:4700::1111"), QStringLiteral(R"([{"host":"1.1.1.1"},{"host":"2606:4700:4700::1111"}])"));
    // Commas inside user info never let a piece of it start a server.
    QCOMPARE(dns("https://user:pa,ss,wo,rd@dns.example"), kSet);
    QCOMPARE(dns("https://user:12,34,56@dns.example"), kSet);
    QCOMPARE(dns("https://u,s,er:pw@dns.example"), kSet);
    // %40 is an '@' too; a backslash ends the authority like a path does.
    QCOMPARE(dns("https://user%40org:1234,secret.pass"), kSet);
    QCOMPARE(dns("https://dns.example.org\\path,secret.token"), QStringLiteral(R"({"host":"dns.example.org","scheme":"https"})"));
}

void SnapshotTest::aLongDefaultGoesWhole() {
    const auto built = build(input());
    const QString geoip = Configs::SettingsValues{}.xray_geoip_url;
    QVERIFY(geoip.size() > Snap::kMaxText);
    QCOMPARE(setting(built, "xray_geoip_url").toString(), geoip);
}

void SnapshotTest::textWithColonsIsNotAHost() {
    QVERIFY(!Snap::AddressParts("socks:user:pass"));
    QVERIFY(!Snap::AddressParts("urn:secret:token"));
    QVERIFY(!Snap::AddressParts("host.example:8443:extra"));
    QVERIFY(!Snap::AddressParts("https://"));
    QVERIFY(!Snap::AddressParts("https://[fe80::1%25eth0]/"));
    const auto parts = Snap::AddressParts("1.1.1.1:53");
    QVERIFY(parts);
    QCOMPARE(parts->first, QString());
    QCOMPARE(parts->second, QStringLiteral("1.1.1.1"));
}

void SnapshotTest::longSentTextIsOnlySetAndRouteActionsAreKnown() {
    Configs::SettingsValues v;
    const QString smuggled = "SmuggledText" + QString(200, u'x');
    v.utlsFingerprint = smuggled;
    for (int i = 1; i <= 500; ++i) v.service_check_disabled.append(QStringLiteral("id%1").arg(i));
    auto in = input(v);
    Snap::RouteInfo crafted;
    crafted.source = QStringLiteral("user");
    for (int i = 0; i < 300; ++i) {
        Snap::RouteRuleInfo rule;
        rule.type = QStringLiteral("Crafted Type %1").arg(i);
        rule.action = QStringLiteral("CraftedAction%1").arg(i);
        rule.outbound = QStringLiteral("CraftedOutbound");
        crafted.rules.append(rule);
    }
    in.route = crafted;
    const auto built = build(in);
    QCOMPARE(canonical(setting(built, "utlsFingerprint")), kSet);
    QCOMPARE(static_cast<int>(setting(built, "service_check_disabled").toArray().size()), Snap::kMaxList);
    const auto routeJson = built.content.value("route").toObject();
    QCOMPARE(canonical(routeJson.value("actions")), QStringLiteral(R"({"other":300})"));
    QCOMPARE(canonical(routeJson.value("types")), QStringLiteral(R"({"other":300})"));
    QVERIFY(absent(built, {"SmuggledText", "CraftedAction", "Crafted Type", "CraftedOutbound"}));
}

void SnapshotTest::groupOptionsKeepOnlySwitchesAndNormalizedValues() {
    Snap::Input in;
    in.groups = {ownGroup(QJsonObject{{"name_filter", "MyPrivateFilter"},
                                      {"name_exclude", "Other"},
                                      {"country_filter", "NL,!RU"},
                                      {"type_exclude", QJsonArray{"vless", "Bad Id!"}},
                                      {"url_test", true},
                                      {"update_interval", 60},
                                      {"hwid_os", "Windows-HWID-OS"}})};
    const auto built = build(in);
    const auto options = built.content.value("groups").toArray().at(0).toObject().value("options");
    QCOMPARE(canonical(options), QStringLiteral(R"({"country_filter":"NL,!RU","name_exclude":{"set":true},"name_filter":{"set":true},)"
                                                R"("type_exclude":["vless"],"update_interval":60,"url_test":true})"));
    QVERIFY(absent(built, {"MyPrivateFilter", "Bad Id", "Windows-HWID-OS"}));
}

void SnapshotTest::anUnsetSecretSaysSo() {
    QCOMPARE(canonical(setting(build(input()), "webdav_pass")), kUnset);
}

void SnapshotTest::aCustomDnsGivesOnlySchemeAndHost() {
    Configs::SettingsValues v;
    v.remote_dns = "https://dns.example.org:8443/dns-query?x=1";
    v.direct_dns = "tls://198.51.100.53:853, udp://[2001:db8::53]:5353";
    const auto built = build(input(v));
    // Crown's scenario «Свой удалённый DNS с путём».
    QCOMPARE(canonical(setting(built, "remote_dns")), QStringLiteral(R"({"host":"dns.example.org","scheme":"https"})"));
    QCOMPARE(canonical(setting(built, "direct_dns")),
             QStringLiteral(R"([{"host":"198.51.100.53","scheme":"tls"},{"host":"2001:db8::53","scheme":"udp"}])"));
    QVERIFY(absent(built, {"8443", "dns-query", "x=1", "5353", ":853"}));
    // A private DNS service names the account in the host: only the service goes.
    Configs::SettingsValues account;
    account.remote_dns = "tls://abc123.dns.nextdns.io";
    account.direct_dns = "dns.nextdns.io, https://Acc0unt7.d.adguard-dns.com/dns-query";
    const auto hidden = build(input(account));
    QCOMPARE(canonical(setting(hidden, "remote_dns")), QStringLiteral(R"({"host":"dns.nextdns.io","scheme":"tls"})"));
    QCOMPARE(canonical(setting(hidden, "direct_dns")),
             QStringLiteral(R"([{"host":"dns.nextdns.io"},{"host":"d.adguard-dns.com","scheme":"https"}])"));
    QVERIFY(absent(hidden, {"abc123", "Acc0unt7"}));
    Configs::SettingsValues more;
    more.remote_dns = "tls://a1b2c3d4e5.cloudflare-gateway.com";
    more.direct_dns = "https://1-stamp9.max.rethinkdns.com/dns-query, 2a07:a8c1::ab:cd12";
    const auto alsoHidden = build(input(more));
    QCOMPARE(canonical(setting(alsoHidden, "remote_dns")), QStringLiteral(R"({"host":"cloudflare-gateway.com","scheme":"tls"})"));
    QCOMPARE(canonical(setting(alsoHidden, "direct_dns")),
             QStringLiteral(R"([{"host":"max.rethinkdns.com","scheme":"https"},{"host":"2a07:a8c0::"}])"));
    QVERIFY(absent(alsoHidden, {"a1b2c3d4e5", "stamp9", "cd12"}));
    Configs::SettingsValues nets;
    nets.remote_dns = "tls://[2a07:a8c0::ab:cd12]:853";
    nets.direct_dns = "2a06:98c1:54::1a2b, 2a07:a8c2::1";
    const auto netsHidden = build(input(nets));
    QCOMPARE(canonical(setting(netsHidden, "remote_dns")), QStringLiteral(R"({"host":"2a07:a8c0::","scheme":"tls"})"));
    QCOMPARE(canonical(setting(netsHidden, "direct_dns")),
             QStringLiteral(R"([{"host":"2a06:98c1:54::"},{"host":"2a07:a8c2::1"}])"));
    QVERIFY(absent(netsHidden, {"cd12", "1a2b"}));
}

void SnapshotTest::aDefaultOrBuiltInAddressGoesAsItIs() {
    Configs::SettingsValues v;
    v.direct_dns = "local";
    v.inbound_address = "0.0.0.0";
    const auto built = build(input(v));
    QCOMPARE(setting(built, "direct_dns").toString(), QStringLiteral("local"));
    QCOMPARE(setting(built, "inbound_address").toString(), QStringLiteral("0.0.0.0"));
    QCOMPARE(setting(built, "remote_dns").toString(), Configs::SettingsValues{}.remote_dns);
}

void SnapshotTest::theUsersOwnJsonGivesOnlyItsTopLevelKeys() {
    Configs::SettingsValues v;
    v.dns_object = R"({"servers":[{"type":"https","server":"203.0.113.77","path":"/OwnDnsPath"}],"final":"own-dns-tag"})";
    v.custom_inbound = R"({"inbounds":[{"type":"socks","listen":"198.51.100.9","users":[{"username":"InUser","password":"InboundPass"}]}]})";
    v.custom_route_global = R"({"rules":[{"domain":["private-intranet.example"]}]})";
    v.inbound_pass = "MixedInboundPassword";
    const auto built = build(input(v));
    QCOMPARE(canonical(setting(built, "dns_object")), QStringLiteral(R"({"keys":["final","servers"],"set":true})"));
    QCOMPARE(canonical(setting(built, "custom_inbound")), QStringLiteral(R"({"keys":["inbounds"],"set":true})"));
    QCOMPARE(canonical(setting(built, "custom_route")), QStringLiteral(R"({"keys":["rules"],"set":true})"));
    QVERIFY(absent(built, {"203.0.113.77", "OwnDnsPath", "own-dns-tag", "198.51.100.9", "InUser", "InboundPass",
                           "MixedInboundPassword", "private-intranet"}));
}

void SnapshotTest::brokenOwnJsonIsOnlySet() {
    QCOMPARE(canonical(Snap::OwnJson("{not json 203.0.113.5")), QStringLiteral(R"({"set":true,"valid":false})"));
}

void SnapshotTest::theWarpAccountAndOtherSecretsAreOnlySet() {
    Configs::SettingsValues v;
    v.warp_private_key = "WarpPrivateKeyBase64==";
    v.warp_ep = "162.159.192.77:2408";
    v.warp_ifc_addrs = {"172.16.0.2/32", "2606:4700:110:8a1e::1/128"};
    v.warp_reserved = {"77", "88", "99"};
    v.core_box_api_secret = "ApiSecretValue0";
    v.sub_custom_hwid_params = "hwid=CustomHwidValue";
    v.user_agent = "MyOwnUserAgentText";
    v.vpn_private_ranges = {"192.168.77.0/24"};
    v.remote_api_key = "RemoteApiKeyValue";
    v.extraCorePaths = {"C:/Users/AlicePrivate/core"};
    v.remote_dns_history = {"https://history-dns.example/q"};
    const auto built = build(input(v));
    QVERIFY(absent(built, {"WarpPrivateKeyBase64", "2408", "172.16.0.2", "2606:4700", "ApiSecretValue0", "CustomHwidValue",
                           "MyOwnUserAgentText", "192.168.77", "RemoteApiKeyValue", "AlicePrivate", "history-dns", "\"77\""}));
    QCOMPARE(canonical(setting(built, "warp_ifc_addrs")), QStringLiteral(R"({"count":2,"set":true})"));
    QCOMPARE(canonical(setting(built, "warp_reserved")), kSet);
}

void SnapshotTest::aForeignServerAndRouteAreNotThere() {
    auto in = input();
    in.selected = Snap::SelectedKind::Foreign;
    in.route = route(QStringLiteral("Foreign Route Name"), QStringLiteral("foreign"));
    const auto built = build(in);
    const auto groups = built.content.value("groups").toArray();
    QCOMPARE(static_cast<int>(groups.size()), 1);
    const auto own = groups.at(0).toObject();
    QCOMPARE(own.value("sub").toString(), Snap::Sha256("crown-telemetry:OwnShortUuid42"));
    // No hwid* options, the user agent only set.
    QVERIFY(!own.value("options").toObject().contains("hwid"));
    QVERIFY(!own.value("options").toObject().contains("hwid_model"));
    QCOMPARE(canonical(own.value("options").toObject().value("user_agent")), kSet);
    QCOMPARE(canonical(built.content.value("selected_server")), QStringLiteral(R"({"foreign":true})"));
    QCOMPARE(built.content.value("selected_kind").toString(), QStringLiteral("foreign"));
    QVERIFY(!built.content.value("route").toObject().contains("name"));
    QVERIFY(absent(built, {"Foreign Route Name", "OwnShortUuid42", "OWN-HWID-777", "Desktop-HWID-MODEL", "OwnAgentText",
                           "sub.crown.test"}));
}

void SnapshotTest::theSubIsTheHashOfTheShortUuid() {
    QCOMPARE(*Snap::ShortUuid(kOwnUrl), QStringLiteral("OwnShortUuid42"));
    QCOMPARE(*Snap::ShortUuid("https://sub.crown.test/api/sub/OwnShortUuid42/singbox"), QStringLiteral("OwnShortUuid42"));
    QVERIFY(!Snap::ShortUuid("https://sub.crown.test/"));
    QVERIFY(!Snap::ShortUuid("https://sub.crown.test/Bad%20Segment"));
    // printf 'crown-telemetry:AbCdEf0123456789' | sha256sum, as the core's own_test.go.
    QCOMPARE(Snap::Sha256("crown-telemetry:AbCdEf0123456789"), Snap::SubHash("https://h.example/AbCdEf0123456789").value());
}

void SnapshotTest::theRouteGivesOnlyCountsAndBuiltInRuleSets() {
    auto in = input();
    in.route = route(QStringLiteral("User Private Route"), QStringLiteral("user"));
    const auto built = build(in);
    const auto r = built.content.value("route").toObject();
    QCOMPARE(r.value("source").toString(), QStringLiteral("user"));
    QCOMPARE(r.value("rules").toInt(), 3);
    QCOMPARE(canonical(r.value("rule_sets")), QStringLiteral(R"(["geosite-ru"])"));
    QCOMPARE(r.value("rule_sets_other").toInt(), 1);
    QCOMPARE(r.value("matchers").toObject().value("ip_cidr").toInt(), 1);
    QCOMPARE(r.value("actions").toObject().value("reject").toInt(), 1);
    QCOMPARE(r.value("actions").toObject().value("route:direct").toInt(), 1);
    QVERIFY(!r.contains("name"));
    QVERIFY(absent(built, {"rules.private.example", "secret-list", "User Private Route"}));
    // Built-in and own routes are named: a fixed token, or the own profile's name.
    in.route = route(QStringLiteral("smart"), QStringLiteral("builtin"));
    QCOMPARE(build(in).content.value("route").toObject().value("name").toString(), QStringLiteral("smart"));
}

void SnapshotTest::anOwnServerIsNamed() {
    auto in = input();
    in.selected = Snap::SelectedKind::Own;
    in.selectedName = QStringLiteral("Нидерланды 1");
    const auto built = build(in);
    QCOMPARE(built.content.value("selected_server").toObject().value("name").toString(), QStringLiteral("Нидерланды 1"));
    QCOMPARE(built.content.value("selected_kind").toString(), QStringLiteral("own"));
    in.selected = Snap::SelectedKind::Auto;
    QCOMPARE(build(in).content.value("selected_kind").toString(), QStringLiteral("auto"));
    QVERIFY(!build(in).content.contains("selected_server"));
}

// Replaces aHugeAppListStaysUnderTheEventLimit (no split tunnel here): rule-set names go first, then groups.
void SnapshotTest::aHugeSnapshotStaysUnderTheEventLimit() {
    auto in = input();
    auto big = route(QStringLiteral("x"), QStringLiteral("user"));
    for (int i = 0; i < 2000; ++i) big.rules[1].ruleSets.append(QStringLiteral("geosite-category-%1-").arg(i) + QString(40, u'a'));
    in.route = big;
    in.builtinRuleSet = [](const QString &) { return true; };
    for (int i = 0; i < 600; ++i) {
        auto group = ownGroup(QJsonObject{{"url_test", true}});
        group.sub = Snap::Sha256(QByteArray::number(i));
        in.groups.append(group);
    }
    const auto built = build(in);
    QVERIFY(built.canonical.size() <= Snap::kMaxContentBytes);
    QVERIFY(built.content.value("truncated").toBool());
    QCOMPARE(static_cast<int>(built.content.value("route").toObject().value("rule_sets").toArray().size()), 0);
    QVERIFY(built.content.value("groups").toArray().size() < 601);
    // The event fields with the hash stay under the core's 64 KiB too.
    QVERIFY(built.Fields().size() <= 64 * 1024 - 1024);
}

void SnapshotTest::aHugeOwnJsonIsBounded() {
    QJsonObject json;
    for (int i = 1; i <= 400; ++i) json.insert(QStringLiteral("key_%1").arg(i), QStringLiteral("203.0.113.%1").arg(i % 250));
    // Free text as a key is only counted.
    json.insert("198.51.100.7 MyHomeBox", 1);
    json.insert("Servers", 2);
    Configs::SettingsValues v;
    v.dns_object = QString::fromUtf8(QJsonDocument(json).toJson());
    const auto built = build(input(v));
    const auto shown = setting(built, "dns_object").toObject();
    QCOMPARE(static_cast<int>(shown.value("keys").toArray().size()), Snap::kMaxJsonKeys);
    QCOMPARE(shown.value("keys_other").toInt(), 2);
    QVERIFY(absent(built, {"203.0.113", "198.51.100.7", "MyHomeBox"}));
    const QString huge = R"({"servers":")" + QString(Snap::kMaxJsonChars, u'x') + R"("})";
    QCOMPARE(canonical(Snap::OwnJson(huge)), QStringLiteral(R"({"large":true,"set":true})"));
}

void SnapshotTest::unlabelledKeysAreOnlyCounted() {
    const QJsonObject crown{{"future_key_one", "FutureValue1"}, {"future_key_two", "x"}, {"managed_route_smart", 4}};
    const auto built = build(input({}, crown));
    QCOMPARE(built.content.value("unlabeled").toInt(), 2);
    QVERIFY(absent(built, {"future_key", "FutureValue1"}));
}

void SnapshotTest::theHashFollowsTheContentNotTheOrder() {
    Configs::SettingsValues v;
    v.vpn_mtu = 1500;
    const auto a = build(input(v, QJsonObject{{"traffic_mode", "smart"}, {"connection_method", "tun"}}));
    const auto b = build(input(v, QJsonObject{{"connection_method", "tun"}, {"traffic_mode", "smart"}}));
    Configs::SettingsValues other = v;
    other.vpn_mtu = 1400;
    const auto c = build(input(other, QJsonObject{{"traffic_mode", "smart"}, {"connection_method", "tun"}}));
    QCOMPARE(a.hash, b.hash);
    QVERIFY(a.hash != c.hash);
    QVERIFY(QRegularExpression("^[0-9a-f]{64}$").match(a.hash).hasMatch());
    QCOMPARE(Snap::Sha256(a.canonical), a.hash);
    // Timestamps, state and the view do not change the hash.
    Configs::SettingsValues state = v;
    state.route_auto_update_last = 1800000000;
    state.mainWindowGeometry = "1,2,3,4";
    state.remote_dns_history = {"x.example"};
    const auto d = build(input(state, QJsonObject{{"traffic_mode", "smart"}, {"connection_method", "tun"},
                                                  {"smart_route_checked_at", 1800000000}, {"tray_hint_shown", true}}));
    QCOMPARE(a.hash, d.hash);
}

void SnapshotTest::effectiveValuesAndUi() {
    Configs::SettingsValues v;
    v.language = 2;
    const auto built = build(input(v, QJsonObject{{"traffic_mode", "smart"}, {"connection_method", "proxy"}, {"advanced_mode", true}}));
    QCOMPARE(setting(built, "vpn_mtu").toInt(), Configs::SettingsValues{}.vpn_mtu);
    QCOMPARE(setting(built, "crown.update_check_auto").toBool(), true);
    QCOMPARE(setting(built, "crown.update_wifi_download").toBool(), true);
    QCOMPARE(setting(built, "crown.traffic_mode").toString(), QStringLiteral("smart"));
    QVERIFY(!built.content.value("settings").toObject().contains("crown.managed_route_smart"));
    const auto ui = built.content.value("ui").toObject();
    QCOMPARE(ui.value("traffic_mode").toString(), QStringLiteral("smart"));
    QCOMPARE(ui.value("service_mode").toString(), QStringLiteral("proxy"));
    QCOMPARE(ui.value("launch").toString(), QStringLiteral("simple"));
    QCOMPARE(ui.value("language").toInt(), 2);
    QVERIFY(ui.value("advanced").toBool());
    // The event fields: the content plus the hash.
    const auto fields = QJsonDocument::fromJson(built.Fields()).object();
    QCOMPARE(fields.value("hash").toString(), built.hash);
    QVERIFY(fields.value("settings").isObject());
    // Defaults of crown.json when it is empty.
    const auto empty = build(input()).content.value("ui").toObject();
    QCOMPARE(empty.value("service_mode").toString(), QStringLiteral("tun"));
    // «Только прокси» (#165) goes as it is kept.
    const auto proxyOnly = build(input(v, QJsonObject{{"connection_method", "proxy_only"}})).content.value("ui").toObject();
    QCOMPARE(proxyOnly.value("service_mode").toString(), QStringLiteral("proxy_only"));
    QVERIFY(empty.value("traffic_mode").isNull());
    QCOMPARE(empty.value("advanced").toBool(true), false);
}

// ---- SnapshotQueueTest

void SnapshotTest::theFirstSnapshotIsQueued() {
    std::optional<SnapshotQueue::State> stored;
    int records = 0;
    const auto record = [&records]() -> std::optional<bool> { ++records; return true; };
    QCOMPARE(SnapshotQueue::Offer(&stored, "a", 1000, record), SnapshotQueue::Outcome::Queued);
    QCOMPARE(records, 1);
    QCOMPARE(stored->hash, QStringLiteral("a"));
    QCOMPARE(stored->at, qint64(1000));
}

void SnapshotTest::anUnchangedSnapshotWaitsADay() {
    const qint64 t0 = 1700000000000;
    std::optional<SnapshotQueue::State> stored = SnapshotQueue::State{"a", t0};
    int records = 0;
    const auto record = [&records]() -> std::optional<bool> { ++records; return true; };
    QCOMPARE(SnapshotQueue::Offer(&stored, "a", t0 + SnapshotQueue::kDayMs - 1, record), SnapshotQueue::Outcome::Unchanged);
    QCOMPARE(records, 0);
    QCOMPARE(SnapshotQueue::Offer(&stored, "a", t0 + SnapshotQueue::kDayMs, record), SnapshotQueue::Outcome::Queued);
    QCOMPARE(records, 1);
    QCOMPARE(SnapshotQueue::Offer(&stored, "a", t0 + SnapshotQueue::kDayMs + 1000, record), SnapshotQueue::Outcome::Unchanged);
}

void SnapshotTest::aChangeIsQueuedAtOnce() {
    const qint64 t0 = 1700000000000;
    std::optional<SnapshotQueue::State> stored = SnapshotQueue::State{"a", t0};
    const auto record = []() -> std::optional<bool> { return true; };
    QCOMPARE(SnapshotQueue::Offer(&stored, "b", t0 + 1, record), SnapshotQueue::Outcome::Queued);
    QCOMPARE(SnapshotQueue::Offer(&stored, "b", t0 + 2, record), SnapshotQueue::Outcome::Unchanged);
}

void SnapshotTest::aClockGoneBackQueuesAgain() {
    const qint64 t0 = 1700000000000;
    std::optional<SnapshotQueue::State> stored = SnapshotQueue::State{"a", t0};
    const auto record = []() -> std::optional<bool> { return true; };
    QCOMPARE(SnapshotQueue::Offer(&stored, "a", t0 - 60000, record), SnapshotQueue::Outcome::Queued);
}

void SnapshotTest::nothingIsRememberedWhileOffOrFailed() {
    const qint64 t0 = 1700000000000;
    std::optional<SnapshotQueue::State> stored = SnapshotQueue::State{"a", t0};
    QCOMPARE(SnapshotQueue::Offer(&stored, "b", t0, []() -> std::optional<bool> { return false; }), SnapshotQueue::Outcome::Off);
    QVERIFY(!stored);
    // The core did not answer: the state stays, the next check tries again.
    stored = SnapshotQueue::State{"a", t0};
    QCOMPARE(SnapshotQueue::Offer(&stored, "b", t0, []() -> std::optional<bool> { return std::nullopt; }), SnapshotQueue::Outcome::Failed);
    QCOMPARE(stored->hash, QStringLiteral("a"));
    // Forgotten (telemetry went off and on): the next one is queued whatever the hash.
    stored.reset();
    QCOMPARE(SnapshotQueue::Offer(&stored, "a", t0 + 1, []() -> std::optional<bool> { return true; }), SnapshotQueue::Outcome::Queued);
}

void SnapshotTest::dueRules() {
    const qint64 t0 = 1700000000000;
    QVERIFY(SnapshotQueue::Due(std::nullopt, "a", t0));
    QVERIFY(SnapshotQueue::Due(SnapshotQueue::State{"a", 0}, "a", t0));
    QVERIFY(!SnapshotQueue::Due(SnapshotQueue::State{"a", t0}, "a", t0 + SnapshotQueue::kDayMs - 1));
    QVERIFY(SnapshotQueue::Due(SnapshotQueue::State{"a", t0}, "a", t0 + SnapshotQueue::kDayMs));
    QVERIFY(SnapshotQueue::Due(SnapshotQueue::State{"a", t0}, "b", t0));
}

void SnapshotTest::theStateFileRoundTrips() {
    QTemporaryDir dir;
    QVERIFY(dir.isValid());
    const QString path = SnapshotQueue::StatePath(dir.path());
    QVERIFY(path.endsWith(QStringLiteral("crown/telemetry/snapshot.json")));
    QVERIFY(!SnapshotQueue::Load(path));
    QVERIFY(SnapshotQueue::Save(path, SnapshotQueue::State{"abc", 1700000000123}));
    const auto loaded = SnapshotQueue::Load(path);
    QVERIFY(loaded);
    QCOMPARE(loaded->hash, QStringLiteral("abc"));
    QCOMPARE(loaded->at, qint64(1700000000123));
    QVERIFY(SnapshotQueue::Save(path, std::nullopt));
    QVERIFY(!QFile::exists(path));
    QFile broken(path);
    QVERIFY(broken.open(QIODevice::WriteOnly));
    broken.write("{not json");
    broken.close();
    QVERIFY(!SnapshotQueue::Load(path));
}

QTEST_GUILESS_MAIN(SnapshotTest)

