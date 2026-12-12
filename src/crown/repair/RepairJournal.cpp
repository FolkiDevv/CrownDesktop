#include "src/crown/repair/RepairJournal.h"

#include <QDateTime>
#include <QDir>
#include <QFile>
#include <QJsonArray>
#include <QJsonDocument>
#include <QJsonObject>
#include <QJsonParseError>
#include <QSaveFile>
#include <QSet>
#include <QUuid>
#include <QtDebug>

namespace Crown::Repair {

    namespace {
        // The file's format: {"version": 1, "changes": [{id, step, kind, keep_if, setting, before, after, at_ms}]}.
        constexpr int kRepairJournalFileVersion = 1;

        QJsonObject repairJournalRecordToJson(const JournalFile::Record &r) {
            return QJsonObject{
                {"id", r.id},
                {"step", r.step},
                {"kind", r.kind},
                {"keep_if", r.keepIf},
                {"setting", r.setting},
                {"before", r.before},
                {"after", r.after},
                {"at_ms", r.atMs},
            };
        }

        std::optional<JournalFile::Record> repairJournalRecordFromJson(const QJsonObject &o) {
            JournalFile::Record r;
            r.id = o.value("id").toString();
            r.step = o.value("step").toString();
            r.kind = o.value("kind").toString();
            r.keepIf = o.value("keep_if").toString();
            r.setting = o.value("setting").toString();
            r.before = o.value("before").toString();
            r.after = o.value("after").toString();
            r.atMs = o.value("at_ms").toInteger();
            if (r.id.isEmpty() || r.setting.isEmpty() || !o.value("before").isString() || !o.value("after").isString()) {
                return std::nullopt;
            }
            return r;
        }
    } // namespace

    // ------------------------------------------------------------------------------------------------ JournalFile

    const QString JournalFile::FileName = QStringLiteral("repair-journal.json");

    QString JournalFile::DefaultPath() {
        return QDir::current().absoluteFilePath(FileName);
    }

    JournalFile::JournalFile(QString path) : m_path(std::move(path)) {}

    bool JournalFile::loadLocked() {
        if (m_loaded) {
            // A removal whose write failed is written again with every later use of the file.
            if (m_dirty && saveLocked()) m_dirty = false;
            return true;
        }
        QFile file(m_path);
        if (!file.exists()) {
            m_loaded = true;
            m_pendingRemovals.clear();
            return true;
        }
        // A file that is there but cannot be read now (another process holds it) is not empty: nothing is written over
        // it, and the next use reads it again.
        if (!file.open(QIODevice::ReadOnly)) {
            qWarning() << "crown repair journal: cannot read" << m_path << file.errorString();
            return false;
        }
        QJsonParseError error{};
        const auto doc = QJsonDocument::fromJson(file.readAll(), &error);
        file.close();
        if (error.error != QJsonParseError::NoError || !doc.isObject()) {
            // Kept aside for a look, never read again: the next change writes a good file.
            const QString aside = m_path + QStringLiteral(".damaged");
            QFile::remove(aside);
            QFile::rename(m_path, aside);
            qWarning() << "crown repair journal: set aside damaged" << m_path << error.errorString();
            m_loaded = true;
            return true;
        }
        // A newer format is left alone: its records are not this build's to drop.
        if (doc.object().value("version").toInt() > kRepairJournalFileVersion) {
            qWarning() << "crown repair journal: newer format, left alone" << m_path;
            return false;
        }
        for (const auto &value : doc.object().value("changes").toArray()) {
            if (auto r = repairJournalRecordFromJson(value.toObject())) {
                m_records += *r;
            } else {
                qWarning() << "crown repair journal: skipping an unreadable change in" << m_path;
            }
        }
        m_loaded = true;
        // Removals asked for while the file could not be read.
        if (!m_pendingRemovals.isEmpty()) {
            const auto before = m_records.size();
            m_records.removeIf([this](const Record &r) { return m_pendingRemovals.contains(r.id); });
            m_pendingRemovals.clear();
            if (m_records.size() != before && !saveLocked()) m_dirty = true;
        }
        return true;
    }

    bool JournalFile::saveLocked() const {
        if (m_records.isEmpty()) {
            // Nothing in effect: no file, so a healthy data directory has none.
            if (!QFile::exists(m_path) || QFile::remove(m_path)) return true;
            qWarning() << "crown repair journal: cannot remove" << m_path;
            return false;
        }
        QJsonArray changes;
        for (const auto &r : m_records) changes += repairJournalRecordToJson(r);
        QSaveFile file(m_path);
        if (!file.open(QIODevice::WriteOnly)) {
            qWarning() << "crown repair journal: cannot write" << m_path << file.errorString();
            return false;
        }
        file.write(QJsonDocument(QJsonObject{{"version", kRepairJournalFileVersion}, {"changes", changes}}).toJson(QJsonDocument::Indented));
        if (!file.commit()) {
            qWarning() << "crown repair journal: cannot save" << m_path << file.errorString();
            return false;
        }
        return true;
    }

    QList<JournalFile::Record> JournalFile::records() {
        std::lock_guard lock(m_mutex);
        if (!loadLocked()) return {};
        return m_records;
    }

    bool JournalFile::add(const Record &record) {
        std::lock_guard lock(m_mutex);
        if (!loadLocked()) return false;
        m_records += record;
        if (saveLocked()) {
            m_dirty = false;
            return true;
        }
        m_records.removeLast();
        return false;
    }

    bool JournalFile::remove(const QString &id) {
        std::lock_guard lock(m_mutex);
        if (!loadLocked()) {
            // Removed once the file can be read again.
            m_pendingRemovals.insert(id);
            return false;
        }
        const auto before = m_records.size();
        m_records.removeIf([&](const Record &r) { return r.id == id; });
        if (m_records.size() == before) return true;
        if (saveLocked()) {
            m_dirty = false;
            return true;
        }
        // Still on disk: a kept change would be put back at the next start. Written again with every later use.
        m_dirty = true;
        return false;
    }

    // ------------------------------------------------------------------------------------------------ RepairJournal

    QString RepairJournal::Entry::recordId() const {
        std::lock_guard lock(m_recordMutex);
        return m_recordId;
    }

    RepairJournal::RepairJournal(OnRestoreFailed onRestoreFailed, OnSuperseded onSuperseded, Atomically atomically,
                                 std::shared_ptr<JournalFile> file)
        : m_onRestoreFailed(std::move(onRestoreFailed)),
          m_onSuperseded(std::move(onSuperseded)),
          m_atomically(std::move(atomically)),
          m_file(std::move(file)) {
        if (!m_atomically) m_atomically = [](const std::function<void()> &block) { block(); };
    }

    QList<RepairJournal::EntryPtr> RepairJournal::applied() const {
        std::lock_guard lock(m_mutex);
        return m_entries;
    }

    QList<RepairJournal::EntryPtr> RepairJournal::unrestored() const {
        std::lock_guard lock(m_mutex);
        QList<EntryPtr> out;
        for (const auto &e : m_entries) {
            if (m_failed.count(e.get()) != 0) out += e;
        }
        return out;
    }

    QList<RepairJournal::EntryPtr> RepairJournal::retriable() const {
        QList<EntryPtr> out;
        for (const auto &e : unrestored()) {
            if (e->retriable) out += e;
        }
        return out;
    }

    QList<RepairJournal::EntryPtr> RepairJournal::retryFailed() {
        return restoreWhere([this](const EntryPtr &e) { return m_failed.count(e.get()) != 0 && e->retriable; });
    }

    QList<RepairJournal::EntryPtr> RepairJournal::takeRetriable() {
        std::lock_guard lock(m_mutex);
        QList<EntryPtr> taken;
        for (const auto &e : m_entries) {
            if (m_failed.count(e.get()) != 0 && e->retriable) taken += e;
        }
        for (const auto &e : taken) {
            m_entries.removeOne(e);
            m_failed.erase(e.get());
        }
        return taken;
    }

    void RepairJournal::adopt(const QList<EntryPtr> &changes) {
        std::lock_guard lock(m_mutex);
        for (const auto &e : changes) {
            m_entries += e;
            m_failed.insert(e.get());
        }
    }

    RepairJournal::EntryPtr RepairJournal::record(const QString &step, const QString &kind, const Options &options,
                                                  std::function<bool(QString *)> restore) {
        auto entry = std::make_shared<Entry>();
        entry->step = step;
        entry->kind = kind;
        entry->keepIf = options.keepIf.isEmpty() ? step : options.keepIf;
        entry->stillOurs = options.stillOurs ? options.stillOurs : [] { return true; };
        entry->reversible = options.reversible;
        entry->retriable = options.retriable;
        entry->key = !options.key.isEmpty() ? options.key : options.persist ? options.persist->setting : QString();
        entry->restore = std::move(restore);
        if (!options.recordId.isEmpty()) {
            entry->m_recordId = options.recordId;
            entry->m_recordFile = m_file;
        } else if (options.persist && m_file) {
            JournalFile::Record r;
            r.id = QUuid::createUuid().toString(QUuid::WithoutBraces);
            r.step = step;
            r.kind = kind;
            r.keepIf = entry->keepIf;
            r.setting = options.persist->setting;
            r.before = options.persist->before;
            r.after = options.persist->after;
            r.atMs = QDateTime::currentMSecsSinceEpoch();
            // Not on disk, not made: a crash before the rollback would leave the change for good.
            if (!m_file->add(r)) return nullptr;
            entry->m_recordId = r.id;
            entry->m_recordFile = m_file;
        }
        std::lock_guard lock(m_mutex);
        m_entries += entry;
        return entry;
    }

    RepairJournal::EntryPtr RepairJournal::record(const QString &step, const std::shared_ptr<RepairFix> &fix, const QString &keepIf) {
        Options options;
        options.keepIf = keepIf;
        options.stillOurs = [fix] { return fix->stillApplied(); };
        options.reversible = fix->reversible();
        if (const auto change = fix->change(); change && fix->reversible()) {
            options.persist = Persist{change->setting, change->before, change->after};
        }
        return record(step, fix->kind(), options, [fix](QString *error) { return fix->restore(error); });
    }

    void RepairJournal::keep(const EntryPtr &entry) {
        if (entry != nullptr) dropRecord(entry);
    }

    bool RepairJournal::contains(const EntryPtr &entry) const {
        std::lock_guard lock(m_mutex);
        return m_entries.contains(entry);
    }

    bool RepairJournal::restore(const EntryPtr &entry) {
        if (entry == nullptr || !contains(entry)) return false;
        if (!run(entry)) return false;
        std::lock_guard lock(m_mutex);
        m_entries.removeOne(entry);
        return true;
    }

    QList<RepairJournal::EntryPtr> RepairJournal::restoreKeptBy(const QString &step) {
        return restoreWhere([&step](const EntryPtr &e) { return e->keepIf == step; });
    }

    QList<RepairJournal::EntryPtr> RepairJournal::restoreAll() {
        return restoreWhere([](const EntryPtr &) { return true; });
    }

    QList<RepairJournal::EntryPtr> RepairJournal::restoreWhere(const std::function<bool(const EntryPtr &)> &predicate) {
        QList<EntryPtr> chosen;
        {
            std::lock_guard lock(m_mutex);
            for (const auto &e : m_entries) {
                if (predicate(e)) chosen += e;
            }
        }
        // Newest first: a later change may stand on an earlier one (the server chosen for the VPN raised after it). A
        // restore that fails stops none of the others — but an older change of the same setting waits for it (its
        // compare would see the newer value and drop it as superseded); it is kept as not put back, for a retry.
        QSet<QString> blocked;
        QList<EntryPtr> restored;
        for (auto it = chosen.crbegin(); it != chosen.crend(); ++it) {
            const auto &entry = *it;
            if (!entry->key.isEmpty() && blocked.contains(entry->key)) {
                std::lock_guard lock(m_mutex);
                m_failed.insert(entry.get());
                continue;
            }
            if (run(entry)) {
                restored += entry;
            } else if (!entry->key.isEmpty()) {
                blocked.insert(entry->key);
            }
        }
        std::lock_guard lock(m_mutex);
        for (const auto &e : restored) m_entries.removeOne(e);
        return restored;
    }

    bool RepairJournal::run(const EntryPtr &entry) {
        bool superseded = false;
        bool ok = true;
        QString error;
        m_atomically([&] {
            if (entry->stillOurs()) {
                ok = entry->restore(&error);
                if (ok) entry->m_reversed = entry->reversible;
            } else {
                superseded = true;
            }
        });
        if (!ok) {
            {
                std::lock_guard lock(m_mutex);
                m_failed.insert(entry.get());
            }
            if (m_onRestoreFailed) m_onRestoreFailed(entry, error);
            return false;
        }
        if (superseded && m_onSuperseded) m_onSuperseded(entry);
        {
            std::lock_guard lock(m_mutex);
            m_failed.erase(entry.get());
        }
        dropRecord(entry);
        return true;
    }

    void RepairJournal::dropRecord(const EntryPtr &entry) {
        QString id;
        std::shared_ptr<JournalFile> file;
        {
            std::lock_guard lock(entry->m_recordMutex);
            id = entry->m_recordId;
            file = entry->m_recordFile;
            entry->m_recordId.clear();
            entry->m_recordFile.reset();
        }
        // The file the record went to, whichever journal holds the entry now. A removal that could not be written stays
        // with the file, which writes it with its next use.
        if (!id.isEmpty() && file) file->remove(id);
    }

    // ------------------------------------------------------------------------------------------------ UnrestoredChanges

    UnrestoredChanges::UnrestoredChanges(RepairJournal::Atomically atomically, RepairJournal::OnRestoreFailed onRestoreFailed,
                                         RepairJournal::OnSuperseded onSuperseded, std::shared_ptr<JournalFile> file)
        : m_carry(std::move(onRestoreFailed), std::move(onSuperseded), std::move(atomically), std::move(file)) {}

    bool UnrestoredChanges::pending() const {
        return !m_carry.retriable().isEmpty();
    }

    void UnrestoredChanges::keep(RepairJournal &journal, const std::shared_ptr<Settler> &settler) {
        const auto changes = journal.takeRetriable();
        if (changes.isEmpty()) return;
        {
            std::lock_guard lock(m_mutex);
            for (const auto &e : changes) m_owners[e.get()] = settler;
        }
        m_carry.adopt(changes);
    }

    void UnrestoredChanges::retry(const std::function<void()> &done) {
        const auto restored = m_carry.retryFailed();
        // Each run's settler once, in the order its first change was put back.
        auto settle = std::make_shared<QList<std::shared_ptr<Settler>>>();
        {
            std::lock_guard lock(m_mutex);
            for (const auto &e : restored) {
                const auto it = m_owners.find(e.get());
                if (it == m_owners.end()) continue;
                if (it->second != nullptr && !settle->contains(it->second)) settle->append(it->second);
                m_owners.erase(it);
            }
        }
        // One after another; each is bounded in time by the settler itself.
        auto next = std::make_shared<std::function<void()>>();
        *next = [settle, next, done] {
            if (settle->isEmpty()) {
                // Copied first: clearing next destroys this very closure, done with it.
                const auto finish = done;
                *next = nullptr;
                if (finish) finish();
                return;
            }
            const auto settler = settle->takeFirst();
            settler->settle(true, [next] {
                if (*next) (*next)();
            });
        };
        (*next)();
    }

    // ------------------------------------------------------------------------------------------------ recovery

    RecoveryResult RecoverInterrupted(const std::shared_ptr<JournalFile> &file, const SettingAccess &access,
                                      const std::function<void(const QString &)> &log) {
        RecoveryResult result;
        const auto say = [&log](const QString &line) {
            if (log) log(line);
        };
        RepairJournal journal(
            [&](const RepairJournal::EntryPtr &e, const QString &error) {
                say(QStringLiteral("rollback after an interrupted run failed: %1 %2: %3").arg(e->kind, e->key, error));
            },
            [&](const RepairJournal::EntryPtr &e) {
                ++result.superseded;
                say(QStringLiteral("rollback after an interrupted run: %1 %2 changed since, kept").arg(e->kind, e->key));
            },
            {}, file);
        for (const auto &r : file->records()) {
            if (!access.read(r.setting).has_value()) {
                ++result.dropped;
                say(QStringLiteral("rollback after an interrupted run: unknown setting %1, dropped").arg(r.setting));
                file->remove(r.id);
                continue;
            }
            RepairJournal::Options options;
            options.keepIf = r.keepIf;
            options.key = r.setting;
            options.recordId = r.id;
            options.stillOurs = [&access, r] { return access.read(r.setting) == std::optional<QString>(r.after); };
            journal.record(r.step, r.kind, options, [&access, &say, r](QString *error) {
                if (!access.write(r.setting, r.before, error)) return false;
                say(QStringLiteral("rollback after an interrupted run: %1 %2 back to '%3'").arg(r.kind, r.setting, r.before));
                return true;
            });
        }
        const auto restored = journal.restoreAll();
        result.restored = static_cast<int>(restored.size()) - result.superseded;
        // A failed write keeps its record on disk: the next start tries again.
        result.failed = static_cast<int>(journal.applied().size());
        return result;
    }

} // namespace Crown::Repair
