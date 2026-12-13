#include "src/crown/routing/RuleInput.h"

#include <algorithm>

#include <QMutex>
#include <QRegularExpression>
#include <QStringList>
#include <QUrl>

#include "src/crown/routing/RoutingModel.h"

namespace {

    // C:\... or \\server\...: Windows compares paths without case.
    bool crownWindowsPath(const QString &path) {
        return path.startsWith(QLatin1String("\\\\")) || (path.size() > 2 && path.at(1) == u':' && path.at(2) == u'\\');
    }

    QString crownProgramKey(const QString &path) {
        return crownWindowsPath(path) ? path.toLower() : path;
    }

} // namespace

namespace Crown::Routing {

    bool IsVpnOutbound(const QString &tag) {
        static const QStringList notVpn = {QStringLiteral("direct"), QStringLiteral("l3-direct"), QStringLiteral("block")};
        return !tag.isEmpty() && !notVpn.contains(tag);
    }

    namespace VpnTraffic {
        namespace {
            QMutex &crownVpnTrafficMutex() {
                static QMutex mutex;
                return mutex;
            }
            // Keyed as ProgramCollector keys a program file.
            QHash<QString, Program> &crownVpnTraffic() {
                static QHash<QString, Program> programs;
                return programs;
            }
        } // namespace

        void Credit(const QString &name, const QString &path, const QString &outbound, qint64 bytes) {
            if (path.isEmpty() || bytes <= 0 || !IsVpnOutbound(outbound)) return;
            QMutexLocker lock(&crownVpnTrafficMutex());
            auto &program = crownVpnTraffic()[crownProgramKey(path)];
            if (program.path.isEmpty()) program = Program{name, path, 0};
            program.bytes += bytes;
        }

        QList<Program> Snapshot() {
            QMutexLocker lock(&crownVpnTrafficMutex());
            return crownVpnTraffic().values();
        }
    } // namespace VpnTraffic

    ProgramEntry &ProgramCollector::entry(const QString &name, const QString &path) {
        const QString key = crownProgramKey(path);
        if (const auto it = m_index.constFind(key); it != m_index.constEnd()) return m_entries[it.value()];
        m_index.insert(key, m_entries.size());
        m_entries << ProgramEntry{name, path};
        return m_entries.last();
    }

    void ProgramCollector::addConnection(const QString &name, const QString &path, bool live, qint64 seenSecs) {
        if (path.isEmpty()) return;
        auto &program = entry(name, path);
        if (live) program.connectedNow = true;
        program.lastSeen = std::max(program.lastSeen, seenSecs);
    }

    void ProgramCollector::addVpnBytes(const QString &name, const QString &path, qint64 bytes) {
        if (path.isEmpty()) return;
        entry(name, path).vpnBytes += std::max<qint64>(0, bytes);
    }

    void ProgramCollector::addProcess(const QString &name, const QString &path) {
        if (path.isEmpty()) return;
        entry(name, path).running = true;
    }

    void ProgramCollector::addSeen(const QString &name, const QString &path, qint64 lastSeen) {
        if (path.isEmpty()) return;
        auto &program = entry(name, path);
        program.lastSeen = std::max(program.lastSeen, lastSeen);
    }

    QList<ProgramEntry> ProgramCollector::ranked() const {
        auto out = m_entries;
        std::stable_sort(out.begin(), out.end(), [](const ProgramEntry &a, const ProgramEntry &b) {
            if (a.vpnBytes != b.vpnBytes) return a.vpnBytes > b.vpnBytes;
            if (a.connectedNow != b.connectedNow) return a.connectedNow;
            if (a.running != b.running) return a.running;
            if (a.lastSeen != b.lastSeen) return a.lastSeen > b.lastSeen;
            if (const int byName = a.name.compare(b.name, Qt::CaseInsensitive); byName != 0) return byName < 0;
            return a.path < b.path;
        });
        return out;
    }

    bool MatchesProgram(const ProgramEntry &program, const QString &query) {
        static const QRegularExpression spaces(QStringLiteral("\\s+"));
        const auto words = query.split(spaces, Qt::SkipEmptyParts);
        return std::all_of(words.begin(), words.end(), [&program](const QString &word) {
            return program.name.contains(word, Qt::CaseInsensitive) || program.path.contains(word, Qt::CaseInsensitive);
        });
    }

    QString ProgramTitle(const QString &path) {
        const qsizetype slash = std::max(path.lastIndexOf(u'\\'), path.lastIndexOf(u'/'));
        QString name = path.mid(slash + 1);
        if (name.endsWith(QLatin1String(".exe"), Qt::CaseInsensitive) && name.size() > 4) name.chop(4);
        return name;
    }

    QString SiteFromText(const QString &text) {
        QString host = text.trimmed();
        if (host.contains(QLatin1String("://"))) {
            const QUrl url(host);
            if (!url.isValid() || url.host().isEmpty()) return {};
            host = url.host();
        } else {
            // example.com/path, example.com?q, example.com#a, example.com:8443
            for (const QChar end : {u'/', u'?', u'#'}) {
                if (const qsizetype at = host.indexOf(end); at > 0) host.truncate(at);
            }
            static const QRegularExpression port(QStringLiteral(":[0-9]{1,5}$"));
            host.remove(port);
        }
        if (host.startsWith(QLatin1String("www."), Qt::CaseInsensitive)) host.remove(0, 4);
        // "www.com" would leave a whole top-level domain with every site under it.
        if (!host.contains(u'.')) return {};
        return CanonicalDomain(host);
    }

} // namespace Crown::Routing
