// The crash files of FolkiDevv/CrownDesktop#102: the scenarios of Crown Android's TelemetryEventFilesTest that are
// about files (at most 10, broken and half-written ones go, a file leaves once and only once the core took it), and
// the record's format. Build with -DCROWN_TESTS=ON: `cmake --build build --target crown_crash_tests`, then run it;
// it prints each check and exits 1 when one fails.

#include <cstdio>
#include <functional>
#include <vector>

#include <QCoreApplication>
#include <QDateTime>
#include <QDir>
#include <QFile>
#include <QJsonArray>
#include <QJsonDocument>
#include <QJsonObject>
#include <QTemporaryDir>
#include <QUuid>

#include "src/crown/telemetry/CrashFolder.h"
#include "src/crown/telemetry/CrashRecord.h"

using Crown::Telemetry::CrashFolder;

namespace {
    int failures = 0;

    void check(bool ok, const char *what) {
        std::printf("%s  %s\n", ok ? "ok  " : "FAIL", what);
        if (!ok) ++failures;
    }

    // The files CrashFolder writes itself carry the real time: the checks' times are around it.
    const qint64 kNow = QDateTime::currentMSecsSinceEpoch();

    QString uuid() { return QUuid::createUuid().toString(QUuid::WithoutBraces); }

    void writeFile(const QString &path, const QByteArray &data, qint64 mtimeMs = kNow) {
        QFile file(path);
        if (!file.open(QIODevice::WriteOnly | QIODevice::Truncate)) return;
        file.write(data);
        file.close();
        QFile touch(path);
        if (!touch.open(QIODevice::ReadWrite)) return;
        touch.setFileTime(QDateTime::fromMSecsSinceEpoch(mtimeMs), QFileDevice::FileModificationTime);
        touch.close();
    }

    QByteArray record(const QString &id) {
        static char out[Crown::CrashRecord::kMaxRecordBytes];
        const Crown::CrashRecord::Frame frames[] = {{"Crown.exe", 0x1a2b}};
        const QByteArray idBytes = id.toLatin1();
        const Crown::CrashRecord::Facts facts{idBytes.constData(), kNow, 5, "1.0.0-pre.7", "0xC0000005", 0, false, frames, 1};
        const auto size = Crown::CrashRecord::Render(facts, out, sizeof(out));
        return {out, static_cast<qsizetype>(size)};
    }

    std::vector<CrashFolder::Entry> drainAll(const CrashFolder &folder, CrashFolder::Take answer = CrashFolder::Take::Done) {
        std::vector<CrashFolder::Entry> seen;
        folder.drain([&](const CrashFolder::Entry &entry) {
            seen.push_back(entry);
            return answer;
        });
        return seen;
    }

    void atMostTenFiles(const QString &dir) {
        const CrashFolder folder(dir);
        bool all = true;
        for (int i = 0; i < CrashFolder::kMaxFiles; ++i) all = folder.writeCoreCrash("panic: x\n", 2, 1, kNow) && all;
        check(all, "atMostTenFiles: ten core crash files are written");
        check(!folder.writeCoreCrash("panic: x\n", 2, 1, kNow), "atMostTenFiles: the eleventh is refused");
        check(folder.count() == 10 && !folder.hasRoom(), "atMostTenFiles: ten files, no room for a record");
    }

    void foreignFilesAreNotCrashFiles(const QString &dir) {
        writeFile(dir + "/Throne_1.0_amd64_20261211-010203.txt", "sidecar");
        writeFile(dir + "/crash-not-an-id.json", "{}");
        writeFile(dir + "/notes.json", "{}");
        const CrashFolder folder(dir);
        check(folder.count() == 0, "aNameThatIsNotAnIdIsRefused: dumps' sidecars and other names are no crash files");
        check(drainAll(folder).empty() && QFile::exists(dir + "/Throne_1.0_amd64_20261211-010203.txt"),
              "aNameThatIsNotAnIdIsRefused: a drain leaves them alone");
    }

    void filesMoveOnceAndAreDeleted(const QString &dir) {
        const CrashFolder folder(dir);
        const QString id = uuid();
        writeFile(dir + "/crash-" + id + ".json", record(id), kNow - 2000);
        QString coreId;
        folder.writeCoreCrash("panic: boom\n\ngoroutine 1 [running]:\n", 2, 42, kNow, &coreId);
        const auto seen = drainAll(folder);
        check(seen.size() == 2, "filesMoveIntoTheQueueOnceAndAreDeleted: both files are handed over");
        check(seen.size() == 2 && seen[0].source == "native_record" && seen[0].valid && seen[0].uptimeS == 5 &&
                  seen[0].payload == record(id),
              "filesMoveIntoTheQueueOnceAndAreDeleted: the record, oldest first, as it was written");
        check(seen.size() == 2 && seen[1].source == "core_stderr" && seen[1].valid && seen[1].exitCode == 2 &&
                  seen[1].uptimeS == 42 && seen[1].payload == "panic: boom\n\ngoroutine 1 [running]:\n",
              "filesMoveIntoTheQueueOnceAndAreDeleted: the core's tail with its exit code and uptime");
        check(folder.count() == 0, "filesMoveIntoTheQueueOnceAndAreDeleted: taken files are deleted");
        check(drainAll(folder).empty(), "filesMoveIntoTheQueueOnceAndAreDeleted: a second drain sends nothing again");
    }

    void filesStayWhenTheQueueCannotBeUsed(const QString &dir) {
        const CrashFolder folder(dir);
        folder.writeCoreCrash("panic: a\n", 2, 1, kNow);
        folder.writeCoreCrash("panic: b\n", 2, 1, kNow);
        int calls = 0;
        const int handled = folder.drain([&](const CrashFolder::Entry &) {
            ++calls;
            return CrashFolder::Take::Keep;
        });
        check(handled == 0 && calls == 1, "filesStayWhenTheQueueCannotBeUsed: \"not ready\" stops at the first file");
        check(folder.count() == 2, "filesStayWhenTheQueueCannotBeUsed: both files stay for the next start");
    }

    void brokenFilesAreDropped(const QString &dir) {
        const CrashFolder folder(dir);
        writeFile(dir + "/crash-" + uuid() + ".json", "not json", kNow - 5000);
        writeFile(dir + "/crash-" + uuid() + ".json", QByteArray(CrashFolder::kMaxPayloadBytes + 1, 'x'), kNow - 4000);
        writeFile(dir + "/crash-" + uuid() + ".json", R"({"v":2,"id":"x"})", kNow - 3000);
        writeFile(dir + "/core-crash-" + uuid() + ".txt", "panic: no header", kNow - 2000);
        writeFile(dir + "/core-crash-" + uuid() + ".txt", "crown-core-crash 1\nexit_code: x\nuptime_s: 1\n\npanic: x", kNow - 1000);
        const auto seen = drainAll(folder);
        bool allBroken = seen.size() == 5;
        for (const auto &entry : seen) allBroken = allBroken && !entry.valid && entry.payload.isEmpty();
        check(allBroken, "brokenFilesAreDropped: junk, oversized, foreign versions and headerless files are not valid");
        check(folder.count() == 0, "brokenFilesAreDropped: and they are deleted");
    }

    void onlyStaleHalfWrittenFilesGo(const QString &dir) {
        const QString stale = dir + "/crash-" + uuid() + ".json.tmp";
        const QString fresh = dir + "/core-crash-" + uuid() + ".txt.tmp";
        writeFile(stale, "{", kNow - CrashFolder::kStaleTmpMs - 1000);
        writeFile(fresh, "crown", kNow - 1000);
        CrashFolder(dir).prune(kNow);
        check(!QFile::exists(stale) && QFile::exists(fresh), "onlyStaleHalfWrittenFilesGo: older than a day goes, a fresh one stays");
    }

    void pruneKeepsTheOldestTenAndDropsOldOnes(const QString &dir) {
        std::vector<QString> paths;
        for (int i = 0; i < 12; ++i) {
            const QString id = uuid();
            paths.push_back(dir + "/crash-" + id + ".json");
            writeFile(paths.back(), record(id), kNow - (12 - i) * 1000);
        }
        const QString old = uuid();
        writeFile(dir + "/crash-" + old + ".json", record(old), kNow - CrashFolder::kMaxAgeMs - 1000);
        CrashFolder(dir).prune(kNow);
        bool oldestStay = true;
        for (int i = 0; i < 10; ++i) oldestStay = oldestStay && QFile::exists(paths[i]);
        check(oldestStay && !QFile::exists(paths[10]) && !QFile::exists(paths[11]),
              "prune: the oldest ten stay, the newest over ten go");
        check(!QFile::exists(dir + "/crash-" + old + ".json"), "prune: a file older than the queue's 7 days goes");
    }

    void theCoreTailIsCut(const QString &dir) {
        const CrashFolder folder(dir);
        const QByteArray tail = "panic: big\n" + QByteArray(100 * 1024, 'y');
        folder.writeCoreCrash(tail, -1, 3, kNow);
        const auto seen = drainAll(folder);
        check(seen.size() == 1 && seen[0].valid && seen[0].payload.size() == CrashFolder::kMaxPayloadBytes &&
                  seen[0].exitCode == -1 && seen[0].payload.startsWith("panic: big"),
              "core tail: at most 64 KiB from the panic line on");
    }

    void theRecordFollowsTheFormat() {
        static char out[Crown::CrashRecord::kMaxRecordBytes];
        std::vector<Crown::CrashRecord::Frame> frames;
        for (int i = 0; i < 40; ++i) frames.push_back({i == 0 ? "/usr/lib/x86_64-linux-gnu/libQt6Core.so.6" : "Crown", 0x400u + i, i != 0});
        frames.push_back({"C:\\Program Files\\Crown\\Crown.exe", 0x10});
        const Crown::CrashRecord::Facts posix{"3f2504e0-4f89-11d3-9a0c-0305e82c3301", kNow, 12, "1.0.0-pre.7 \"q\"", nullptr,
                                              6, true, frames.data(), static_cast<int>(frames.size()), "ee1786682dfd"};
        const auto size = Crown::CrashRecord::Render(posix, out, sizeof(out));
        QJsonParseError error{};
        const auto object = QJsonDocument::fromJson(QByteArray(out, static_cast<qsizetype>(size)), &error).object();
        check(size > 0 && error.error == QJsonParseError::NoError, "record: valid JSON");
        check(object.value("v").toInt() == 1 && object.value("id").toString() == "3f2504e0-4f89-11d3-9a0c-0305e82c3301" &&
                  object.value("t").toDouble() == double(kNow) && object.value("uptime_s").toInt() == 12 &&
                  object.value("vn").toString() == "1.0.0-pre.7 \"q\"",
              "record: v, id, t, uptime_s, vn");
        check(object.value("signal").toInt() == 6 && object.value("abort").toBool() && !object.contains("win_exception"),
              "record: POSIX has signal and abort, no win_exception");
        const auto list = object.value("frames").toArray();
        check(list.size() == Crown::CrashRecord::kMaxFrames, "record: at most 30 frames");
        check(list.first().toObject().value("module").toString() == "libQt6Core.so.6" &&
                  list.first().toObject().value("rel_pc").toString() == "0x400",
              "record: a module is its file name without the path, rel_pc in hex");
        check(!list.first().toObject().contains("build_id") &&
                  list.at(1).toObject().value("build_id").toString() == "ee1786682dfd",
              "record: the build-id on the client's own frames only");

        const Crown::CrashRecord::Frame one[] = {{"C:\\Program Files\\Crown\\Crown.exe", 0xabc}};
        const Crown::CrashRecord::Facts windows{"id", kNow, 0, "v", "0xC0000005", 0, false, one, 1};
        const auto winSize = Crown::CrashRecord::Render(windows, out, sizeof(out));
        const auto win = QJsonDocument::fromJson(QByteArray(out, static_cast<qsizetype>(winSize))).object();
        check(win.value("win_exception").toString() == "0xC0000005" && !win.contains("signal") && !win.contains("abort") &&
                  win.value("frames").toArray().first().toObject().value("module").toString() == "Crown.exe",
              "record: Windows has win_exception, no signal, no abort when it was none");
        check(!win.value("frames").toArray().first().toObject().contains("build_id"), "record: no build-id, no field");
        check(Crown::CrashRecord::Render(windows, out, 32) == 0, "record: a record that does not fit is not written");
    }

    void inFreshDir(const char *, const std::function<void(const QString &)> &scenario) {
        QTemporaryDir dir;
        scenario(dir.path());
    }
} // namespace

int main(int argc, char **argv) {
    QCoreApplication app(argc, argv);
    inFreshDir("ten", atMostTenFiles);
    inFreshDir("foreign", foreignFilesAreNotCrashFiles);
    inFreshDir("once", filesMoveOnceAndAreDeleted);
    inFreshDir("stay", filesStayWhenTheQueueCannotBeUsed);
    inFreshDir("broken", brokenFilesAreDropped);
    inFreshDir("tmp", onlyStaleHalfWrittenFilesGo);
    inFreshDir("prune", pruneKeepsTheOldestTenAndDropsOldOnes);
    inFreshDir("tail", theCoreTailIsCut);
    theRecordFollowsTheFormat();
    std::printf("%s: %d failed\n", failures == 0 ? "PASS" : "FAIL", failures);
    return failures == 0 ? 0 : 1;
}
