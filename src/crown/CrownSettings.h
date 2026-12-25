#pragma once

#include <QJsonObject>
#include <QJsonValue>
#include <QObject>
#include <QString>

namespace Crown {

    // Crown's own settings: a JSON file in the data directory, apart from Throne's SettingsValues, so a new key needs no
    // change in Throne's files. Each feature names its keys next to its code (see src/crown/README.md). Throne's own
    // settings (remember_*, sub_auto_update, spmode_*) stay in Engine::SettingsService.
    class CrownSettings : public QObject {
        Q_OBJECT

    public:
        static CrownSettings *instance();

        QJsonValue value(const QString &key) const;
        // Every stored value, as in the file.
        QJsonObject values() const { return m_values; }
        bool boolValue(const QString &key, bool fallback) const;
        QString stringValue(const QString &key, const QString &fallback) const;

        // Writes the file at once; an unchanged value neither writes nor emits.
        void setValue(const QString &key, const QJsonValue &value);

        QString filePath() const { return m_path; }

        // "crown.json": the file's name in the data directory and its entry in the settings part of a backup, which
        // Engine::BackupArchive reads from disk (any thread) and hands back to restoreBackup().
        static const QString BackupEntry;
        // The connection method stays on this device. A backup must not switch another machine to proxy-only.
        static QByteArray forBackup(const QByteArray &bytes);
        // Main thread. Replaces portable values and writes the file. Invalid JSON leaves the file alone.
        bool restoreBackup(const QByteArray &bytes);

    signals:
        void changed(const QString &key);

    private:
        explicit CrownSettings(QObject *parent = nullptr);
        void load();
        void save() const;

        QString m_path;
        QJsonObject m_values;
    };

}
