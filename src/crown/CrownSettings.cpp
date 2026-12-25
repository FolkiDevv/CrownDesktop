#include "src/crown/CrownSettings.h"

#include <QCoreApplication>
#include <QDir>
#include <QFile>
#include <QJsonDocument>
#include <QJsonParseError>
#include <QSaveFile>
#include <QtDebug>

namespace Crown {

    CrownSettings *CrownSettings::instance() {
        static auto *settings = new CrownSettings(QCoreApplication::instance());
        return settings;
    }

    // The working directory is the data directory once Engine::Bootstrap::OpenDataDir has run, as for Throne's own files.
    CrownSettings::CrownSettings(QObject *parent) : QObject(parent), m_path(QDir::current().absoluteFilePath(BackupEntry)) {
        load();
    }

    void CrownSettings::load() {
        QFile file(m_path);
        if (!file.exists()) return;
        if (!file.open(QIODevice::ReadOnly)) {
            qWarning() << "crown settings: cannot read" << m_path << file.errorString();
            return;
        }
        QJsonParseError error{};
        const auto doc = QJsonDocument::fromJson(file.readAll(), &error);
        // A damaged file falls back to the defaults; the next change writes a good one over it.
        if (error.error != QJsonParseError::NoError || !doc.isObject()) {
            qWarning() << "crown settings: ignoring damaged" << m_path << error.errorString();
            return;
        }
        m_values = doc.object();
    }

    void CrownSettings::save() const {
        QSaveFile file(m_path);
        if (!file.open(QIODevice::WriteOnly)) {
            qWarning() << "crown settings: cannot write" << m_path << file.errorString();
            return;
        }
        file.write(QJsonDocument(m_values).toJson(QJsonDocument::Indented));
        if (!file.commit()) qWarning() << "crown settings: cannot save" << m_path << file.errorString();
    }

    QJsonValue CrownSettings::value(const QString &key) const {
        return m_values.value(key);
    }

    bool CrownSettings::boolValue(const QString &key, bool fallback) const {
        const auto v = m_values.value(key);
        return v.isBool() ? v.toBool() : fallback;
    }

    QString CrownSettings::stringValue(const QString &key, const QString &fallback) const {
        const auto v = m_values.value(key);
        return v.isString() ? v.toString() : fallback;
    }

    const QString CrownSettings::BackupEntry = QStringLiteral("crown.json");

    QByteArray CrownSettings::forBackup(const QByteArray &bytes) {
        const auto doc = QJsonDocument::fromJson(bytes);
        if (!doc.isObject()) return {};
        auto values = doc.object();
        values.remove(QStringLiteral("connection_method"));
        return QJsonDocument(values).toJson();
    }

    bool CrownSettings::restoreBackup(const QByteArray &bytes) {
        QJsonParseError error{};
        const auto doc = QJsonDocument::fromJson(bytes, &error);
        if (error.error != QJsonParseError::NoError || !doc.isObject()) {
            qWarning() << "crown settings: the backup's crown.json is damaged:" << error.errorString();
            return false;
        }
        const QJsonObject old = m_values;
        m_values = doc.object();
        // Inserting an undefined value also removes a key imported from an older backup.
        m_values.insert(QStringLiteral("connection_method"), old.value(QStringLiteral("connection_method")));
        save();
        QStringList keys = old.keys() + m_values.keys();
        keys.removeDuplicates();
        for (const auto &key : std::as_const(keys)) {
            if (old.value(key) != m_values.value(key)) emit changed(key);
        }
        return true;
    }

    void CrownSettings::setValue(const QString &key, const QJsonValue &value) {
        if (value.isUndefined() || value.isNull()) {
            if (!m_values.contains(key)) return;
            m_values.remove(key);
        } else {
            if (m_values.value(key) == value) return;
            m_values.insert(key, value);
        }
        save();
        emit changed(key);
    }

}
