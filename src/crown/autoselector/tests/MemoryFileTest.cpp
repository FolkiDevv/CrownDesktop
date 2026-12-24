// The file with what «Авто» learned (ADR 0014).
#include <QDir>
#include <QFile>
#include <QTemporaryDir>
#include <QTest>

#ifdef Q_OS_UNIX
#include <sys/stat.h>
#endif

#include "src/crown/autoselector/MemoryFile.h"

namespace MemoryFile = Crown::AutoSelector::MemoryFile;

class MemoryFileTest : public QObject {
    Q_OBJECT

private slots:
    void init() {
        m_dir = std::make_unique<QTemporaryDir>();
        QVERIFY(m_dir->isValid());
        m_path = m_dir->filePath(QStringLiteral("crown/auto-memory.json"));
    }

    void nothingKept() {
        QVERIFY(MemoryFile::Read(m_path).isEmpty());
    }

    void comesBackAsItWas() {
        QString error;
        const QByteArray first(R"({"version":1})");
        const QByteArray second("\0\xff{}\r\n", 6);
        QVERIFY2(MemoryFile::Write(m_path, first, &error), qPrintable(error));
        QCOMPARE(MemoryFile::Read(m_path), first);
        QVERIFY2(MemoryFile::Write(m_path, second, &error), qPrintable(error));
        QCOMPARE(MemoryFile::Read(m_path), second);
    }

    // A core that knows nothing must not replace what an earlier one learned.
    void emptyKeepsTheOld() {
        QString error;
        QVERIFY(MemoryFile::Write(m_path, "learned", &error));
        QVERIFY(MemoryFile::Write(m_path, {}, &error));
        QCOMPARE(MemoryFile::Read(m_path), QByteArray("learned"));
    }

    void tooLargeIsNotOurs() {
        QString error;
        QVERIFY(MemoryFile::Write(m_path, QByteArray(MemoryFile::kMaxBytes, 'x'), &error));
        QCOMPARE(MemoryFile::Read(m_path).size(), MemoryFile::kMaxBytes);
        QFile file(m_path);
        QVERIFY(file.open(QIODevice::Append));
        QCOMPARE(file.write("x"), 1);
        file.close();
        QVERIFY(MemoryFile::Read(m_path).isEmpty());
    }

    void onlyARegularFile() {
        QVERIFY(QDir().mkpath(m_path));
        QVERIFY(MemoryFile::Read(m_path).isEmpty());
#ifdef Q_OS_UNIX
        // Opening a pipe nobody writes to would wait forever.
        const auto pipe = m_dir->filePath(QStringLiteral("pipe"));
        QCOMPARE(mkfifo(QFile::encodeName(pipe).constData(), 0600), 0);
        QVERIFY(MemoryFile::Read(pipe).isEmpty());
#endif
    }

    void sayWhyItWasNotWritten() {
        // A file where the folder should be.
        QFile blocker(m_dir->filePath(QStringLiteral("crown")));
        QVERIFY(blocker.open(QIODevice::WriteOnly));
        blocker.close();
        QString error;
        QVERIFY(!MemoryFile::Write(m_path, "learned", &error));
        QVERIFY(!error.isEmpty());
    }

private:
    std::unique_ptr<QTemporaryDir> m_dir;
    QString m_path;
};

QTEST_GUILESS_MAIN(MemoryFileTest)
#include "MemoryFileTest.moc"
