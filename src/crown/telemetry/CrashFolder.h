#pragma once

#include <functional>

#include <QByteArray>
#include <QString>

// The crash files waiting for the core (FolkiDevv/CrownDesktop#102), in the crash folder next to the dumps:
// crash-<id>.json (the client's record, src/crown/telemetry/CrashRecord.h) and core-crash-<id>.txt (the stderr tail of
// a core that panicked). As the event files of Crown Android (TelemetryEventFiles): at most 10, a full folder takes no
// new one (the first crashes of a loop say more than its repeats), each file is written aside and renamed, and a file
// leaves only once the core took it. Plain files, no state elsewhere: the next start of the GUI hands them over.
namespace Crown::Telemetry {
    class CrashFolder {
    public:
        static constexpr int kMaxFiles = 10;
        // A record is at most 64 KiB, and so is a core's tail.
        static constexpr qint64 kMaxPayloadBytes = 64 * 1024;
        // A core crash file is its header and its tail.
        static constexpr qint64 kMaxCoreFileBytes = kMaxPayloadBytes + 1024;
        // A half-written file older than this belongs to a process that died while writing it.
        static constexpr qint64 kStaleTmpMs = 24LL * 60 * 60 * 1000;
        // The queue of the core drops an event older than this (TelemetryStore's age): so does the folder.
        static constexpr qint64 kMaxAgeMs = 7LL * 24 * 60 * 60 * 1000;

        // What the core takes: CrownTelemetryReportCrash's fields.
        struct Entry {
            // "native_record" or "core_stderr".
            QString source;
            QByteArray payload;
            int exitCode = 0;
            qint64 uptimeS = 0;
            // False for a file that is not one of ours (broken, too big): the caller drops it.
            bool valid = false;
            QString fileName;
        };

        // What the caller did with an entry: Done deletes its file, Keep stops the drain and keeps it and the rest.
        enum class Take { Done, Keep };

        explicit CrashFolder(QString dir);

        QString dir() const { return m_dir; }

        // The crash files there now.
        int count() const;
        bool hasRoom() const { return count() < kMaxFiles; }

        // At the start: half-written files older than a day, files over the age limit and the files over 10 (the newest
        // of them) go.
        void prune(qint64 nowMs) const;

        // The stderr tail of a core that panicked, with its exit code and how long it ran. False when the folder is full
        // or the write failed. id receives the file's id.
        bool writeCoreCrash(const QByteArray &tail, int exitCode, qint64 uptimeS, qint64 nowMs, QString *id = nullptr) const;

        // Hands each crash file, oldest first, to take, and deletes it once take says Done. take gets the files that are
        // not ours too (valid = false), and is expected to answer Done for them. Returns the files handled.
        int drain(const std::function<Take(const Entry &)> &take) const;

        // Reads one crash file; valid = false when it is broken.
        static Entry read(const QString &path);

    private:
        QString m_dir;
    };
} // namespace Crown::Telemetry
