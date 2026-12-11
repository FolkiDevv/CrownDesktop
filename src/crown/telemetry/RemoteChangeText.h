#pragma once

#include <QJsonArray>
#include <QJsonValue>
#include <QObject>
#include <QStringList>

namespace Crown::Telemetry {

    // One setting of a remote change: its contract key and the values before (Null when unknown, as in the history the
    // core keeps) and after.
    struct RemoteSetting {
        QString key;
        QJsonValue before = QJsonValue::Null;
        QJsonValue after = QJsonValue::Null;
    };

    // The short text of a remote change in the client's language, one line per setting and per action, as
    // RemoteChangeText of FolkiDevv/Crown (S/telemetry/RemoteChangeNotification.kt). Never any text of the operator:
    // labels and values are the client's own; a DNS address shows only its scheme and host, a server its name cut short.
    class RemoteChangeText : public QObject {
        Q_OBJECT

    public:
        // settings in the order of the contract's keys; actions the wire list of the change ([{action, server}]);
        // skipped the result's skipped list ("key:reason", "action:reason"), empty while the change is applied.
        static QStringList Lines(const QList<RemoteSetting> &settings, const QJsonArray &actions, const QStringList &skipped);

        // «Настройки изменены администратором».
        static QString Title();
        // «Администратор», the author shown in the history.
        static QString Author();
        // «Применено», «Применено частично», «Отклонено», «Применяется» (status "").
        static QString Status(const QString &status);

        // scheme://host of each DNS address of a comma list; built-in names as they are; at most 160 characters.
        static QString DnsShown(const QString &value);

        // The label of a setting key, "" for a key the client does not show.
        static QString Label(const QString &key);
        // A setting's value as the client shows it.
        static QString Value(const QString &key, const QJsonValue &value);
    };

}
