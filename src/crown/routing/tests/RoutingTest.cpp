// «Сервисы маршрутизации» and «Свои правила» in the profile of «Умный» (FolkiDevv/CrownDesktop#163): the order of the
// rules, what is stored and read back, and that a rebuild from the stored state keeps them.

#include <QJsonArray>
#include <QJsonDocument>
#include <QJsonObject>
#include <QSet>
#include <QTest>

#include "src/crown/routing/RuleInput.h"
#include "src/crown/routing/RoutingModel.h"

using namespace Crown::Routing;

namespace {

    // Bypass_Russia as RouteRule::to_share_json gives it: DNS, the private networks, Russian rule sets.
    QJsonArray bypassRussia() {
        return QJsonArray{
            QJsonObject{{"type", "custom"}, {"name", "imported rule #1"}, {"action", "hijack-dns"}, {"protocol", QJsonArray{"dns"}}},
            QJsonObject{{"type", "custom"}, {"name", "imported rule #2"}, {"action", "route"}, {"ip_is_private", true}, {"outbound", "direct"}},
            QJsonObject{{"type", "custom"},
                        {"name", "imported rule #3"},
                        {"action", "route"},
                        {"outbound", "direct"},
                        {"rule_set", QJsonArray{"geoip-ru", "geosite-ru"}}},
        };
    }

    ServiceList sampleList() {
        ServiceList list;
        list.version = 3;
        list.groups = {{"launchers", "Игры и лаунчеры", ""}, {"games", "Популярные игры", ""}};
        list.services = {
            {"steam", "launchers", "Steam", "", Direction::Direct,
             {ServiceRule{{RuleSet{"geosite-steam", "https://example.org/geosite/steam.srs"}}, {}, std::nullopt}}},
            {"epic", "launchers", "Epic Games", "", Direction::Direct,
             {ServiceRule{{RuleSet{"geosite-epicgames", "https://example.org/geosite/epicgames.srs"}}, {}, std::nullopt}}},
            {"cs2", "games", "Counter-Strike 2", "", Direction::Direct, {ServiceRule{{}, {"cs2.exe"}, std::nullopt}}},
            {"twitch", "", "Twitch", "", Direction::Direct,
             {ServiceRule{{RuleSet{"", "https://example.org/roscomvpn/twitch-ads.srs"}}, {}, Direction::Vpn},
              ServiceRule{{RuleSet{"", "https://example.org/roscomvpn/twitch.srs"}}, {}, std::nullopt}}},
        };
        return list;
    }

    ComposeHooks hooks() {
        return ComposeHooks{
            [](const QString &name) { return name == QLatin1String("geosite-steam"); },
            // A versioned folder, as ProcessRules::HasVersionedFolder finds one.
            [](const QString &path) {
                return path.contains(QLatin1String("\\app-1.2.3\\")) ? QStringLiteral("^C:\\\\Apps\\\\Discord\\\\") : QString();
            },
        };
    }

    QStringList names(const QJsonArray &rules) {
        QStringList out;
        for (const auto &rule : rules) out << rule.toObject().value("name").toString();
        return out;
    }

    QJsonObject byName(const QJsonArray &rules, const QString &name) {
        for (const auto &rule : rules) {
            if (rule.toObject().value("name").toString() == name) return rule.toObject();
        }
        return {};
    }

} // namespace

class RoutingTest : public QObject {
    Q_OBJECT

private slots:
    void ownRuleSummaryChecksFilesOnlyWhenRebuilt() {
        QList<OwnRule> rules{
            {OwnRule::Kind::Program, Direction::Direct, "/opt/game"},
            {OwnRule::Kind::Program, Direction::Vpn, "/opt/chat"},
            {OwnRule::Kind::Domain, Direction::Vpn, "example.org"},
        };
        int probes = 0;
        bool missing = true;
        const auto probe = [&](const QString &path) {
            ++probes;
            return missing && path == QLatin1String("/opt/chat");
        };
        auto summary = SummarizeOwnRules(rules, probe);
        QCOMPARE(probes, 2);
        QCOMPARE(summary.direct, 1);
        QCOMPARE(summary.vpn, 1);
        QVERIFY(summary.missingPrograms.contains(QStringLiteral("/opt/chat")));
        missing = false;
        QCOMPARE(summary.ready(), 2);
        QCOMPARE(summary.total(), 3);
        QCOMPARE(probes, 2);

        summary = SummarizeOwnRules(rules, probe);
        QCOMPARE(summary.ready(), 3);
        QCOMPARE(summary.vpn, 2);
        QVERIFY(summary.missingPrograms.isEmpty());
        QCOMPARE(probes, 4);
        rules.removeFirst();
        summary = SummarizeOwnRules(rules, probe);
        QCOMPARE(summary.direct, 0);
        QCOMPARE(summary.total(), 2);
        QCOMPARE(probes, 5);
    }

    void ownRulesThenServicesThenTheBase() {
        const QList<OwnRule> own = {
            {OwnRule::Kind::Domain, Direction::Vpn, "example.com"},
            {OwnRule::Kind::Program, Direction::Direct, "C:\\Games\\game.exe"},
            {OwnRule::Kind::Program, Direction::Vpn, "C:\\Apps\\Discord\\app-1.2.3\\Discord.exe"},
            {OwnRule::Kind::Domain, Direction::Direct, "bank.ru"},
            {OwnRule::Kind::Program, Direction::Vpn, "C:\\Tools\\tool.exe"},
        };
        const auto rules = ComposeRules(bypassRussia(), sampleList(), {}, own, hooks());
        QCOMPARE(names(rules), (QStringList{
                                   "imported rule #1",
                                   "imported rule #2",
                                   "Own rules: programs direct",
                                   "Own rules: programs through the VPN",
                                   "Own rules: program folders through the VPN",
                                   "Own rules: sites direct",
                                   "Own rules: sites through the VPN",
                                   "Service: Steam",
                                   "Service: Epic Games",
                                   "Service: Counter-Strike 2",
                                   "Service: Twitch",
                                   "Service: Twitch (2)",
                                   "imported rule #3",
                               }));

        const auto programs = byName(rules, "Own rules: programs direct");
        QCOMPARE(programs.value("outbound").toString(), QStringLiteral("direct"));
        QCOMPARE(programs.value("action").toString(), QStringLiteral("route"));
        QCOMPARE(programs.value("process_path").toArray(), (QJsonArray{"C:\\Games\\game.exe"}));
        QCOMPARE(byName(rules, "Own rules: programs through the VPN").value("outbound").toString(), QStringLiteral("proxy"));
        QCOMPARE(byName(rules, "Own rules: programs through the VPN").value("process_path").toArray(), (QJsonArray{"C:\\Tools\\tool.exe"}));
        // A program whose folder changes with updates: the whole install folder.
        QCOMPARE(byName(rules, "Own rules: program folders through the VPN").value("process_path_regex").toArray(),
                 (QJsonArray{"^C:\\\\Apps\\\\Discord\\\\"}));
        QCOMPARE(byName(rules, "Own rules: sites direct").value("domain_suffix").toArray(), (QJsonArray{"bank.ru"}));
        QCOMPARE(byName(rules, "Own rules: sites through the VPN").value("domain_suffix").toArray(), (QJsonArray{"example.com"}));

        // Games by process name.
        QCOMPARE(byName(rules, "Service: Counter-Strike 2").value("process_name").toArray(), (QJsonArray{"cs2.exe"}));
        QCOMPARE(byName(rules, "Service: Counter-Strike 2").value("outbound").toString(), QStringLiteral("direct"));
    }

    void ruleSetsByListNameOnlyWhenTheClientKnowsIt() {
        const auto rules = ComposeRules({}, sampleList(), {}, {}, hooks());
        QCOMPARE(byName(rules, "Service: Steam").value("rule_set").toArray(), (QJsonArray{"geosite-steam"}));
        QCOMPARE(byName(rules, "Service: Epic Games").value("rule_set").toArray(), (QJsonArray{"https://example.org/geosite/epicgames.srs"}));
    }

    void switchesAndFixedDirections() {
        Choices choices{{"steam", Direction::Vpn}, {"twitch", Direction::Vpn}, {"gone", Direction::Direct}};
        const auto rules = ComposeRules({}, sampleList(), choices, {}, hooks());
        QCOMPARE(byName(rules, "Service: Steam").value("outbound").toString(), QStringLiteral("proxy"));
        QCOMPARE(byName(rules, "Service: Epic Games").value("outbound").toString(), QStringLiteral("direct"));
        // Twitch's service addresses go through the VPN whatever the switch, and come first.
        QCOMPARE(byName(rules, "Service: Twitch").value("outbound").toString(), QStringLiteral("proxy"));
        QCOMPARE(byName(rules, "Service: Twitch (2)").value("outbound").toString(), QStringLiteral("proxy"));

        choices.insert("twitch", Direction::Direct);
        const auto direct = ComposeRules({}, sampleList(), choices, {}, hooks());
        QCOMPARE(byName(direct, "Service: Twitch").value("outbound").toString(), QStringLiteral("proxy"));
        QCOMPARE(byName(direct, "Service: Twitch (2)").value("outbound").toString(), QStringLiteral("direct"));
        // A choice for a service the list no longer has changes nothing.
        QCOMPARE(names(direct).size(), 5);
    }

    void aRebuildFromTheStoredStateKeepsServicesAndOwnRules() {
        const QList<OwnRule> own = {{OwnRule::Kind::Program, Direction::Direct, "C:\\Games\\game.exe"},
                                    {OwnRule::Kind::Domain, Direction::Vpn, "example.com"}};
        const Choices choices{{"steam", Direction::Vpn}};
        const auto first = ComposeRules(bypassRussia(), sampleList(), choices, own, hooks());

        // The mode applied again: everything comes back from crown.json.
        const auto storedList = ServiceListFromJson(QJsonDocument::fromJson(QJsonDocument(ServiceListToJson(sampleList())).toJson()).object());
        const auto storedChoices = ChoicesFromJson(QJsonDocument::fromJson(QJsonDocument(ChoicesToJson(choices)).toJson()).array());
        const auto storedOwn = OwnRulesFromJson(QJsonDocument::fromJson(QJsonDocument(OwnRulesToJson(own)).toJson()).array());
        QCOMPARE(storedList, sampleList());
        QCOMPARE(storedChoices, choices);
        QCOMPARE(storedOwn, own);
        QCOMPARE(ComposeRules(bypassRussia(), storedList, storedChoices, storedOwn, hooks()), first);

        // A new Bypass_Russia keeps them: they do not live in the profile.
        QJsonArray newer = bypassRussia();
        newer.append(QJsonObject{{"type", "custom"}, {"name", "imported rule #4"}, {"action", "route"}, {"outbound", "direct"},
                                 {"rule_set", QJsonArray{"geosite-category-ru"}}});
        const auto rebuilt = ComposeRules(newer, storedList, storedChoices, storedOwn, hooks());
        QCOMPARE(rebuilt.size(), first.size() + 1);
        QCOMPARE(names(rebuilt).last(), QStringLiteral("imported rule #4"));
        QVERIFY(names(rebuilt).contains("Own rules: programs direct"));
        QCOMPARE(byName(rebuilt, "Service: Steam").value("outbound").toString(), QStringLiteral("proxy"));
    }

    void onlyTheLeadingServiceRulesStayFirst() {
        QVERIFY(IsLeadingServiceRule(QJsonObject{{"action", "hijack-dns"}, {"protocol", QJsonArray{"dns"}}}));
        QVERIFY(IsLeadingServiceRule(QJsonObject{{"action", "sniff"}}));
        QVERIFY(IsLeadingServiceRule(QJsonObject{{"action", "route"}, {"ip_is_private", true}, {"outbound", "direct"}, {"invert", false}}));
        // Narrowed private networks, or private networks through the VPN, are the base's own choice.
        QVERIFY(!IsLeadingServiceRule(QJsonObject{{"action", "route"}, {"ip_is_private", true}, {"outbound", "direct"}, {"port", QJsonArray{"80"}}}));
        QVERIFY(!IsLeadingServiceRule(QJsonObject{{"action", "route"}, {"ip_is_private", true}, {"outbound", "proxy"}}));
        QVERIFY(!IsLeadingServiceRule(QJsonObject{{"action", "route"}, {"outbound", "direct"}, {"rule_set", QJsonArray{"geosite-ru"}}}));
        QVERIFY(!IsLeadingServiceRule(QJsonObject{{"action", "reject"}}));

        // A rule after the first ordinary one stays in its place.
        QJsonArray base = bypassRussia();
        base.append(QJsonObject{{"type", "custom"}, {"name", "late dns"}, {"action", "hijack-dns"}});
        const auto rules = ComposeRules(base, {}, {}, {{OwnRule::Kind::Domain, Direction::Direct, "a.ru"}}, hooks());
        QCOMPARE(names(rules), (QStringList{"imported rule #1", "imported rule #2", "Own rules: sites direct", "imported rule #3", "late dns"}));
    }

    void ruleNamesStayUnique() {
        QJsonArray base{QJsonObject{{"type", "custom"}, {"name", "Service: Steam"}, {"action", "route"}, {"outbound", "direct"},
                                    {"domain", QJsonArray{"a.ru"}}}};
        const auto rules = ComposeRules(base, sampleList(), {}, {}, hooks());
        const QStringList all = names(rules);
        QCOMPARE(QSet<QString>(all.cbegin(), all.cend()).size(), all.size());
        QVERIFY(all.contains("Service: Steam (2)"));
    }

    void localizedServiceLabelsAreDisplayOnly() {
        auto list = sampleList();
        list.groups[1].subtitle = "сама игра, по имени процесса";
        list.services[1].title = "Новое название";
        const auto shown = DisplayServices(list);
        QCOMPARE(shown.groups[0].title, QString("Games and launchers"));
        QCOMPARE(shown.groups[1].subtitle, QString("game traffic by process name"));
        QCOMPARE(shown.services[1].title, list.services[1].title);
        QCOMPARE(shown.services[1].id, list.services[1].id);
        QCOMPARE(list.groups[0].title, QString("Игры и лаунчеры"));
        QVERIFY(ServiceSummary(shown, {}, {}, Direction::Direct).contains("Popular games"));
    }

    void summaryFollowsGroupsExceptionsAndAvailability() {
        const auto list = sampleList();
        QCOMPARE(ServiceSummary(list, {}, {}, Direction::Direct),
                 QStringList({"Игры и лаунчеры", "Популярные игры", "Twitch video"}));
        QCOMPARE(ServiceSummary(list, {}, {}, Direction::Vpn), QStringList({"Twitch service addresses"}));
        const Choices choices{{"steam", Direction::Vpn}};
        QCOMPARE(ServiceSummary(list, choices, {}, Direction::Vpn), QStringList({"Steam", "Twitch service addresses"}));
        QCOMPARE(ServiceSummary(list, choices, {"twitch"}, Direction::Direct), QStringList({"Популярные игры", "Epic Games"}));
        QCOMPARE(ServiceSummary(list, {}, {"epic", "twitch", "cs2"}, Direction::Direct), QStringList({"Steam"}));
    }

    void groupSwitch() {
        const auto list = sampleList();
        QCOMPARE(GroupDirection(list, "launchers", {}), std::optional<Direction>(Direction::Direct));
        QCOMPARE(GroupDirection(list, "launchers", {{"steam", Direction::Vpn}}), std::optional<Direction>());
        QCOMPARE(GroupDirection(list, "launchers", {{"steam", Direction::Vpn}, {"epic", Direction::Vpn}}), std::optional<Direction>(Direction::Vpn));
        QCOMPARE(GroupDirection(list, "nothing", {}), std::optional<Direction>());
        QCOMPARE(list.servicesOf("launchers"), (QStringList{"steam", "epic"}));
        QCOMPARE(list.servicesOf(""), QStringList());
    }

    void storedChoicesAreIdsAndDirections() {
        const Choices choices{{"steam", Direction::Vpn}, {"ai", Direction::Direct}};
        QCOMPARE(ChoicesToJson(choices), (QJsonArray{"ai:direct", "steam:vpn"}));
        const auto read = ChoicesFromJson(QJsonArray{"steam:vpn", "Bad Id:vpn", "epic:maybe", ":vpn", 7, "ai:direct"});
        QCOMPARE(read, choices);
        QCOMPARE(ChoicesFromJson(QJsonObject{{"steam", "vpn"}}), Choices());
    }

    void storedOwnRulesAreChecked() {
        const QJsonArray stored{
            QJsonObject{{"kind", "program"}, {"direction", "direct"}, {"value", "C:\\Games\\game.exe"}},
            QJsonObject{{"kind", "program"}, {"direction", "vpn"}, {"value", "C:\\Games\\game.exe"}},       // repeated
            QJsonObject{{"kind", "program"}, {"direction", "direct"}, {"value", "game.exe"}},              // not a path
            QJsonObject{{"kind", "domain"}, {"direction", "vpn"}, {"value", "Example.COM"}},               // not canonical
            QJsonObject{{"kind", "domain"}, {"direction", "sideways"}, {"value", "example.com"}},           // bad direction
            QJsonObject{{"kind", "keyword"}, {"direction", "vpn"}, {"value", "example"}},                  // unknown kind
            QJsonObject{{"kind", "domain"}, {"direction", "vpn"}, {"value", "example.com"}},
        };
        const auto rules = OwnRulesFromJson(stored);
        QCOMPARE(rules, (QList<OwnRule>{{OwnRule::Kind::Program, Direction::Direct, "C:\\Games\\game.exe"},
                                        {OwnRule::Kind::Domain, Direction::Vpn, "example.com"}}));

        QJsonArray many;
        for (int i = 0; i < kMaxOwnRules + 10; ++i) {
            many << QJsonObject{{"kind", "domain"}, {"direction", "direct"}, {"value", QStringLiteral("site%1.ru").arg(i)}};
        }
        QCOMPARE(OwnRulesFromJson(many).size(), kMaxOwnRules);
    }

    void domains() {
        QCOMPARE(CanonicalDomain("  Example.COM "), QStringLiteral("example.com"));
        QCOMPARE(CanonicalDomain("*.example.com"), QStringLiteral("example.com"));
        QCOMPARE(CanonicalDomain(".example.com."), QStringLiteral("example.com"));
        QCOMPARE(CanonicalDomain("ru"), QStringLiteral("ru"));
        QCOMPARE(CanonicalDomain(QString::fromUtf8("пример.рф")), QStringLiteral("xn--e1afmkfd.xn--p1ai"));
        for (const char *bad : {"", "https://example.com", "example.com/path", "example.com:443", "user@example.com", "10.0.0.1",
                                "1.2", "-bad.com", "bad-.com", "a..b", "exa mple.com", "ex*ample.com", "C:\\Games\\game.exe"}) {
            QVERIFY2(CanonicalDomain(QString::fromUtf8(bad)).isEmpty(), bad);
        }
        QVERIFY(CanonicalDomain(QString(64, u'a') + ".com").isEmpty());
    }

    void programPaths() {
        QVERIFY(IsProgramPath("C:\\Games\\game.exe"));
        QVERIFY(IsProgramPath("\\\\server\\share\\app.exe"));
        QVERIFY(IsProgramPath("/usr/bin/curl"));
        QVERIFY(IsProgramPath("/Applications/Discord.app/Contents/MacOS/Discord"));
        for (const char *bad : {"", "game.exe", "C:/Games/game.exe", "C:\\Games\\", " C:\\Games\\game.exe", "Games\\game.exe", "/", "\\\\"}) {
            QVERIFY2(!IsProgramPath(QString::fromUtf8(bad)), bad);
        }
        QVERIFY(!IsProgramPath(QStringLiteral("C:\\Games\\ga\nme.exe")));
        QVERIFY(!IsProgramPath(QStringLiteral("C:\\Games\\game") + QChar(0x202E) + QStringLiteral("exe.exe")));
    }

    void aDeeperSiteGoesBeforeItsParent() {
        const QList<OwnRule> own = {
            {OwnRule::Kind::Domain, Direction::Direct, "google.com"},
            {OwnRule::Kind::Domain, Direction::Vpn, "mail.google.com"},
            {OwnRule::Kind::Domain, Direction::Direct, "docs.google.com"},
            {OwnRule::Kind::Domain, Direction::Vpn, "example.com"},
        };
        const auto rules = ComposeRules({}, {}, {}, own, hooks());
        QCOMPARE(names(rules), (QStringList{"Own rules: sites direct", "Own rules: sites through the VPN", "Own rules: sites direct (2)",
                                            "Own rules: sites through the VPN (2)"}));
        QCOMPARE(rules.at(0).toObject().value("domain_suffix").toArray(), (QJsonArray{"docs.google.com"}));
        QCOMPARE(rules.at(1).toObject().value("domain_suffix").toArray(), (QJsonArray{"mail.google.com"}));
        QCOMPARE(rules.at(2).toObject().value("domain_suffix").toArray(), (QJsonArray{"google.com"}));
        QCOMPARE(rules.at(3).toObject().value("domain_suffix").toArray(), (QJsonArray{"example.com"}));
    }

    void folderRulesStayNarrow() {
        const QStringList broad = {"C:\\Users\\me", "C:\\Users\\me\\AppData\\Local", "C:\\Users\\me\\AppData\\Local\\Programs", "/home/me"};
        for (const char *wide : {"D:", "D:\\Portable", "C:\\Program Files", "/opt", "/", "\\\\srv\\share", "c:\\users\\ME\\appdata\\local",
                                 "C:\\Users\\me\\AppData\\Local\\Programs", "/home/me", "C:/Apps/Discord", ""}) {
            QVERIFY2(!IsNarrowFolder(QString::fromUtf8(wide), broad), wide);
        }
        for (const char *narrow : {"C:\\Program Files\\Discord", "C:\\Users\\me\\AppData\\Local\\Discord", "/opt/app", "\\\\srv\\share\\app",
                                   "/home/me/apps"}) {
            QVERIFY2(IsNarrowFolder(QString::fromUtf8(narrow), broad), narrow);
        }
        // On Linux a path's case counts.
        QVERIFY(IsNarrowFolder(QStringLiteral("/home/Me"), broad));
    }

    void storedListIsChecked() {
        QJsonObject json = ServiceListToJson(sampleList());
        QJsonArray services = json.value("services").toArray();
        services << QJsonObject{{"id", "Bad Id"}, {"title", "x"}, {"default", "direct"}, {"rules", QJsonArray{}}};
        services << QJsonObject{{"id", "both"}, {"title", "Both"}, {"default", "direct"},
                                {"rules", QJsonArray{QJsonObject{{"ruleSets", QJsonArray{QJsonObject{{"listName", ""}, {"url", "https://a/b.srs"}}}},
                                                                 {"processNames", QJsonArray{"a.exe"}}}}}};
        services << QJsonObject{{"id", "plain"}, {"title", "Plain"}, {"default", "direct"},
                                {"rules", QJsonArray{QJsonObject{{"ruleSets", QJsonArray{QJsonObject{{"listName", ""}, {"url", "http://a/b.srs"}}}}}}}};
        services << QJsonObject{{"id", "steam"}, {"title", "Steam again"}, {"default", "vpn"},
                                {"rules", QJsonArray{QJsonObject{{"processNames", QJsonArray{"steam.exe"}}}}}};
        json.insert("services", services);
        QCOMPARE(ServiceListFromJson(json), sampleList());
        QCOMPARE(ServiceListFromJson({}).version, 0);
        QVERIFY(ServiceListFromJson({}).services.isEmpty());
    }

    // «Добавить программу» (#164): most through the VPN on top, one entry per file whatever the source.
    void programsMostThroughVpnFirst() {
        ProgramCollector collector;
        collector.addProcess("notepad.exe", "C:\\Windows\\notepad.exe");
        collector.addSeen("Zoom.exe", "C:\\Users\\me\\AppData\\Roaming\\Zoom\\bin\\Zoom.exe", 1000);
        collector.addConnection("qbittorrent.exe", "C:\\Program Files\\qBittorrent\\qbittorrent.exe", true, 2000);
        collector.addConnection("qbittorrent.exe", "C:\\Program Files\\qBittorrent\\qbittorrent.exe", false, 1900);
        collector.addVpnBytes("qbittorrent.exe", "C:\\Program Files\\qBittorrent\\qbittorrent.exe", 1000);
        // The same file in another case is the same program: Windows paths ignore case.
        collector.addProcess("qBittorrent.exe", "c:\\program files\\qbittorrent\\QBITTORRENT.EXE");
        // A program that has quit: only VpnTraffic still knows its bytes.
        collector.addVpnBytes("game.exe", "D:\\Games\\game.exe", 5000);
        collector.addConnection("game.exe", "D:\\Games\\game.exe", false, 1500);
        // Direct traffic is not counted, but the program is still offered.
        collector.addConnection("steam.exe", "C:\\Steam\\steam.exe", true, 2000);
        collector.addConnection("blocked.exe", "C:\\x\\blocked.exe", false, 1200);
        // Without a path there is nothing to write a rule for.
        collector.addConnection("svc", "", true, 2000);
        collector.addVpnBytes("svc", "", 1 << 30);
        collector.addProcess("System", "");

        const auto ranked = collector.ranked();
        QStringList order;
        for (const auto &program : ranked) order << program.name;
        QCOMPARE(order, (QStringList{"game.exe", "qbittorrent.exe", "steam.exe", "notepad.exe", "blocked.exe", "Zoom.exe"}));
        QCOMPARE(ranked[1].vpnBytes, qint64(1000));
        QVERIFY(ranked[1].running);
        QVERIFY(ranked[1].connectedNow);
        QCOMPARE(ranked[1].lastSeen, qint64(2000));
        QCOMPARE(ranked[2].vpnBytes, qint64(0));
        QVERIFY(!ranked[3].connectedNow);

        // VpnTraffic: VPN bytes only, one entry per program file (Windows case ignored), kept across calls.
        VpnTraffic::Credit("t1.exe", "C:\\T\\t1.exe", "proxy", 300);
        VpnTraffic::Credit("t1.exe", "c:\\t\\T1.EXE", "warp-bypass", 200);
        VpnTraffic::Credit("t1.exe", "C:\\T\\t1.exe", "direct", 1 << 20);
        VpnTraffic::Credit("t2.exe", "C:\\T\\t2.exe", "direct", 1 << 20);
        VpnTraffic::Credit("t3.exe", "", "proxy", 1 << 20);
        const auto counted = VpnTraffic::Snapshot();
        QCOMPARE(counted.size(), qsizetype(1));
        QCOMPARE(counted[0].path, QStringLiteral("C:\\T\\t1.exe"));
        QCOMPARE(counted[0].bytes, qint64(500));

        QVERIFY(IsVpnOutbound("proxy"));
        QVERIFY(IsVpnOutbound("warp-bypass"));
        QVERIFY(!IsVpnOutbound("direct"));
        QVERIFY(!IsVpnOutbound("l3-direct"));
        QVERIFY(!IsVpnOutbound(""));
    }

    void programSearchAndTitle() {
        const ProgramEntry zoom{"Zoom.exe", "C:\\Users\\me\\AppData\\Roaming\\Zoom\\bin\\Zoom.exe"};
        QVERIFY(MatchesProgram(zoom, ""));
        QVERIFY(MatchesProgram(zoom, "  zoom "));
        QVERIFY(MatchesProgram(zoom, "roaming ZOOM"));
        QVERIFY(!MatchesProgram(zoom, "zoom discord"));
        QCOMPARE(ProgramTitle(zoom.path), QStringLiteral("Zoom"));
        QCOMPARE(ProgramTitle("/usr/bin/firefox"), QStringLiteral("firefox"));
        QCOMPARE(ProgramTitle("C:\\x\\.exe"), QStringLiteral(".exe"));
    }

    // «Добавить сайт»: a pasted link gives its site; what is no site gives nothing.
    void siteFromText() {
        QCOMPARE(SiteFromText("https://www.YouTube.com/watch?v=1"), QStringLiteral("youtube.com"));
        QCOMPARE(SiteFromText("  mail.example.com/inbox "), QStringLiteral("mail.example.com"));
        QCOMPARE(SiteFromText("example.com:8443"), QStringLiteral("example.com"));
        QCOMPARE(SiteFromText("example.com?q=1#top"), QStringLiteral("example.com"));
        QCOMPARE(SiteFromText("*.example.com"), QStringLiteral("example.com"));
        QCOMPARE(SiteFromText(QString::fromUtf8("пример.рф")), QStringLiteral("xn--e1afmkfd.xn--p1ai"));
        QCOMPARE(SiteFromText(QString::fromUtf8("https://пример.рф/путь")), QStringLiteral("xn--e1afmkfd.xn--p1ai"));
        QCOMPARE(SiteFromText("www.example.com"), QStringLiteral("example.com"));
        for (const char *bad : {"", "not a site", "www.com", "10.0.0.1", "https://10.0.0.1/", "user@example.com", "C:\\Games\\game.exe", "https://"}) {
            QVERIFY2(SiteFromText(QString::fromUtf8(bad)).isEmpty(), bad);
        }
    }
};

QTEST_GUILESS_MAIN(RoutingTest)
#include "RoutingTest.moc"
