#pragma once

#include <QJsonObject>
#include <QJsonValue>
#include <QObject>
#include <QString>

namespace Crown {

    // Crown's own settings: a JSON file in the data directory, apart from Throne's SettingsValues, so a new key needs no
    // change in Throne's files. Each feature names its keys next to its code (see src/crown/README.md). Throne's own
    // settings (remember_*, sub_auto_update, the connection method) stay in Engine::SettingsService.
    class CrownSettings : public QObject {
        Q_OBJECT

    public:
        static CrownSettings *instance();

        QJsonValue value(const QString &key) const;
        bool boolValue(const QString &key, bool fallback) const;
        QString stringValue(const QString &key, const QString &fallback) const;

        // Writes the file at once; an unchanged value neither writes nor emits.
        void setValue(const QString &key, const QJsonValue &value);

        QString filePath() const { return m_path; }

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
