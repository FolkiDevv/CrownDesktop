#pragma once

#include <atomic>
#include <functional>
#include <map>
#include <memory>
#include <mutex>
#include <optional>
#include <set>

#include <QList>
#include <QSet>
#include <QString>

#include "src/crown/repair/RepairFix.h"

// The rollback journal of «Починка»: S/repair/RepairFixes.kt of Crown for Android (RepairJournal, UnrestoredChanges)
// with every rule of it, plus a file on disk (openspec persist-repair-rollback-journal): a change is written to
// repair-journal.json before it is applied and leaves the file once it is kept or put back, so a client that crashed or
// was killed in between puts it back at its next start (RecoverInterrupted), compare and set, before the first Start.
//
// Pure: Qt Core only, no Throne type, so RepairJournalSelftest.cpp builds without the app.
namespace Crown::Repair {

    // The changes of «Починка» on disk, so they outlive the process. One file per data directory; every journal of the
    // process writes into the same one. Each change is written before it is applied and removed once kept or put back.
    // Thread-safe; each change rewrites the whole file (QSaveFile), which holds a handful of records at most.
    class JournalFile {
    public:
        // One change in effect: the setting the client wrote, and its values before and after.
        struct Record {
            QString id;
            QString step;
            QString kind;
            QString keepIf;
            QString setting;
            QString before;
            QString after;
            qint64 atMs = 0;
        };

        // "repair-journal.json", next to crown.json in the data directory.
        static const QString FileName;
        // The file in the working directory, which is the data directory once Engine::Bootstrap::OpenDataDir has run.
        static QString DefaultPath();

        explicit JournalFile(QString path);

        QString path() const { return m_path; }

        // The changes in effect, oldest first. A missing file has none; a damaged one is set aside (renamed with a
        // ".damaged" suffix) and counts as empty.
        QList<Record> records();

        // Writes the file with record added; false when it could not be written (the fix must not be applied then).
        bool add(const Record &record);
        // Writes the file without the record of id; true when it is gone from disk (also when there was none). On false the
        // removal is kept and written with a later use of the file.
        bool remove(const QString &id);

    private:
        // False while the file is there but cannot be read (held by another process, a newer format): nothing is written
        // over it then.
        bool loadLocked();
        bool saveLocked() const;

        QString m_path;
        std::mutex m_mutex;
        bool m_loaded = false;
        QList<Record> m_records;
        // A removal whose write failed: written again with every later use of the file.
        bool m_dirty = false;
        // Removals asked for while the file could not be read.
        QSet<QString> m_pendingRemovals;
    };

    // What «Починка» changed so far in a run, in order, with how to put each change back (design.md D8: every fix
    // registers its rollback). The run records a fix before applying it, removes it again when its recheck fails, and
    // puts back everything left when the run is stopped. keepIf ties a change to the check that must pass for it to
    // stay: the fix's own check, or for the VPN raised for the checks through it, «Сайты через VPN».
    class RepairJournal {
    public:
        class Entry {
        public:
            // The check the change was made for.
            QString step;
            // The fix shown as «исправлено»; empty for a change that is no fix of its own (the VPN raised for the checks).
            QString kind;
            // The check whose failure puts the change back.
            QString keepIf;
            // Whether the value this change wrote is still in place (RepairFix::stillApplied).
            std::function<bool()> stillOurs;
            // Whether a restore reverses the change (RepairFix::reversible).
            bool reversible = true;
            // Whether a later run may retry a failed restore (UnrestoredChanges). False for a change bound to this run,
            // such as the VPN it started: a retry later could stop a VPN the user started since.
            bool retriable = true;
            // The setting the change wrote, when one is known. Changes of one setting form a chain (A → B → C): they are
            // put back newest first, and an older one waits while a newer one of the same setting is not put back.
            QString key;
            // Puts the change back; false, with why, when it could not.
            std::function<bool(QString *error)> restore;

            // The change was put back by a restore that reversed it (not superseded, not provider content).
            bool reversed() const { return m_reversed.load(); }
            // The id of its record in the journal file; empty while it has none.
            QString recordId() const;

        private:
            friend class RepairJournal;
            std::atomic<bool> m_reversed{false};
            mutable std::mutex m_recordMutex;
            QString m_recordId;
            // The file its record is in: a journal that adopts the entry removes it there.
            std::shared_ptr<JournalFile> m_recordFile;
        };

        using EntryPtr = std::shared_ptr<Entry>;

        // A change on disk: written to the journal file before the change is applied (record), so a process that dies
        // before the change is kept or put back leaves it there for RecoverInterrupted.
        struct Persist {
            QString setting;
            QString before;
            QString after;
        };

        struct Options {
            // Empty: the step itself.
            QString keepIf;
            // Empty: always ours.
            std::function<bool()> stillOurs;
            bool reversible = true;
            bool retriable = true;
            // Empty: persist's setting, if any.
            QString key;
            // Written to the journal file (when the journal has one) before record returns.
            std::optional<Persist> persist;
            // A record already in the file (RecoverInterrupted): the entry takes it over, nothing is written.
            QString recordId;
        };

        // A restore that failed: the entry stays in the journal (a later rollback tries it again) and the others go on
        // being restored.
        using OnRestoreFailed = std::function<void(const EntryPtr &, const QString &error)>;
        // A change whose setting was changed since by something else: dropped without a write.
        using OnSuperseded = std::function<void(const EntryPtr &)>;
        // Runs one compare-and-set (the check whether the change is still in place, and the restore) so that no other
        // writer can come between them. On the desktop the settings are written on the main thread only, where the
        // journal runs, so the default just calls it.
        using Atomically = std::function<void(const std::function<void()> &)>;

        explicit RepairJournal(OnRestoreFailed onRestoreFailed = {}, OnSuperseded onSuperseded = {}, Atomically atomically = {},
                               std::shared_ptr<JournalFile> file = {});

        // The changes in effect, oldest first.
        QList<EntryPtr> applied() const;
        // The changes a rollback tried to put back and could not, oldest first (still in effect).
        QList<EntryPtr> unrestored() const;
        // The unrestored changes a later run may try again (Entry::retriable).
        QList<EntryPtr> retriable() const;
        // Tries the retriable changes again, newest first; returns those put back now.
        QList<EntryPtr> retryFailed();
        // Hands the retriable changes over (oldest first) to another journal (adopt); they leave this one.
        QList<EntryPtr> takeRetriable();
        // Takes over changes still to be put back, after the ones it holds (they are newer).
        void adopt(const QList<EntryPtr> &changes);

        // Records a change about to be made. With options.persist and a file, the record is on disk when this returns;
        // nullptr when it could not be written: the change must not be made then (it could not be put back after a
        // crash).
        EntryPtr record(const QString &step, const QString &kind, const Options &options, std::function<bool(QString *)> restore);

        // Records fix (its kind, change, stillApplied, reversible and restore), persisted when it changes a setting and
        // is reversible. nullptr when the file could not be written.
        EntryPtr record(const QString &step, const std::shared_ptr<RepairFix> &fix, const QString &keepIf = {});

        // The fix helped and stays: its record leaves the file, so a later crash does not put it back; it stays in the
        // journal, so a stop of this run still does (connection-repair "Остановка").
        void keep(const EntryPtr &entry);

        // Puts entry back; true when it was in effect and is put back now (a failed restore keeps it in effect).
        bool restore(const EntryPtr &entry);
        // Puts back the changes that stay only while step passes; returns those put back.
        QList<EntryPtr> restoreKeptBy(const QString &step);
        // Puts back every change, newest first (the stop); returns those put back.
        QList<EntryPtr> restoreAll();

    private:
        QList<EntryPtr> restoreWhere(const std::function<bool(const EntryPtr &)> &predicate);
        bool run(const EntryPtr &entry);
        void dropRecord(const EntryPtr &entry);
        bool contains(const EntryPtr &entry) const;

        OnRestoreFailed m_onRestoreFailed;
        OnSuperseded m_onSuperseded;
        Atomically m_atomically;
        std::shared_ptr<JournalFile> m_file;

        mutable std::mutex m_mutex;
        QList<EntryPtr> m_entries;
        // Entries whose last restore failed: still in effect, to be tried again.
        std::set<Entry *> m_failed;
    };

    // Lets the running VPN take restored values up: ClientRepairFixes::settle in the app, a fake in the self-test.
    class Settler {
    public:
        virtual ~Settler() = default;
        // With wait, done runs once the VPN took the values up (at most 120 s); without, at once.
        virtual void settle(bool wait, const std::function<void()> &done) = 0;
    };

    // The changes of earlier runs of «Починка» that could not be put back (RepairJournal::unrestored): kept with the
    // settler of the run that made them and tried again before the next run reads or changes any setting. Their records
    // stay in the journal file meanwhile, so a client closed before the retry puts them back at its next start.
    class UnrestoredChanges {
    public:
        explicit UnrestoredChanges(RepairJournal::Atomically atomically = {}, RepairJournal::OnRestoreFailed onRestoreFailed = {},
                                   RepairJournal::OnSuperseded onSuperseded = {}, std::shared_ptr<JournalFile> file = {});

        // Whether some change is still waiting to be put back.
        bool pending() const;

        // After a run: takes over its changes that a later run may retry and that could not be put back.
        void keep(RepairJournal &journal, const std::shared_ptr<Settler> &settler);

        // Before a run: tries every carried change again, the newest first; the VPN takes what was put back up, and done
        // runs after that. The run calls it only when it was not stopped before its start (retryUnlessCancelled).
        void retry(const std::function<void()> &done = {});

    private:
        // One journal for the changes of every run, oldest first: the chain rule of a setting (an older change waits
        // while a newer one of the same setting is not put back) holds across runs too.
        RepairJournal m_carry;
        mutable std::mutex m_mutex;
        // The settler of the run that made each carried change.
        std::map<RepairJournal::Entry *, std::shared_ptr<Settler>> m_owners;
    };

    // How RecoverInterrupted reads and writes a setting by the key its record names.
    struct SettingAccess {
        // The value now; nullopt for a key it does not know.
        std::function<std::optional<QString>(const QString &key)> read;
        // Writes value; false, with why, when it could not.
        std::function<bool(const QString &key, const QString &value, QString *error)> write;
    };

    struct RecoveryResult {
        // Put back to the value before the change.
        int restored = 0;
        // Changed since by something else: the newer value stays, the record goes.
        int superseded = 0;
        // Could not be written: the record stays for the next start.
        int failed = 0;
        // A setting this build does not know: the record goes.
        int dropped = 0;

        bool any() const { return restored + superseded + failed + dropped > 0; }
    };

    // At the start of the client, before the first Start: puts back every change a run of «Починка» left in the file
    // (the client crashed or was killed before the change was kept or put back), newest first, compare and set — only
    // while the setting still holds the value the run wrote; the chain rule of a setting holds. log gets one line per
    // change.
    RecoveryResult RecoverInterrupted(const std::shared_ptr<JournalFile> &file, const SettingAccess &access, const std::function<void(const QString &)> &log = {});

} // namespace Crown::Repair
