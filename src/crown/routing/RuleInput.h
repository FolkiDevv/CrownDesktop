#pragma once

#include <QHash>
#include <QList>
#include <QString>

// What the dialogs of «Свои правила» in «Маршрутизация» take (FolkiDevv/CrownDesktop#164): the programs «Добавить
// программу» offers (what the core sees connecting and running and what the traffic statistics remember, one entry per
// program file, ranked by how much of it goes through the VPN) and the site typed into «Добавить сайт». Without Qt
// Widgets and without the core: crown_routing_test covers it.
namespace Crown::Routing {

    struct ProgramEntry {
        // The file name, as the core reports it (Discord.exe).
        QString name;
        // The full path, in the core's spelling.
        QString path;
        // Bytes up and down through the VPN in the connections the core still keeps (since it started).
        qint64 vpnBytes = 0;
        // A process of it is running now.
        bool running = false;
        // It has a connection open now.
        bool connectedNow = false;
        // Epoch seconds it was last seen on the network; 0: never.
        qint64 lastSeen = 0;
    };

    // Whether a connection's outbound tag is the VPN: not direct (Throne's "direct", "l3-direct"), not blocked, not
    // empty. "warp-bypass" is the VPN too: the user's server when WARP is in front of it.
    bool IsVpnOutbound(const QString &tag);

    // Gathers what each source knows of a program file into one entry. Programs without a path are left out: a rule of
    // «Свои правила» is written by path.
    class ProgramCollector {
    public:
        // A connection the core keeps: live (open now) or closed at seenSecs.
        void addConnection(const QString &name, const QString &path, const QString &outbound, qint64 bytes, bool live, qint64 seenSecs);
        // A running process.
        void addProcess(const QString &name, const QString &path);
        // A program the traffic statistics remember.
        void addSeen(const QString &name, const QString &path, qint64 lastSeen);

        // Most through the VPN first; then open connections, running, last seen, the name.
        QList<ProgramEntry> ranked() const;

    private:
        ProgramEntry &entry(const QString &name, const QString &path);
        QHash<QString, qsizetype> m_index;
        QList<ProgramEntry> m_entries;
    };

    // The picker's search: every word of the query in the file name or the path, case ignored. An empty query matches all.
    bool MatchesProgram(const ProgramEntry &program, const QString &query);

    // The name a program rule shows: the file name without ".exe".
    QString ProgramTitle(const QString &path);

    // The site of «Добавить сайт» as a rule takes it (CanonicalDomain): a pasted link gives its host, a leading "www." and
    // a port are dropped. Empty when the text is no site.
    QString SiteFromText(const QString &text);

} // namespace Crown::Routing
