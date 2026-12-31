#pragma once

#include <QObject>

#include "src/crown/connection/LocalProxy.h"

namespace Crown::Ui {
    class SettingsPage;
    class SettingsRow;
    class Switch;
    class TextButton;

    // The Connection and Advanced tabs edit the same listener as Classic.
    class ProxySettings final : public QObject {
        Q_OBJECT

    public:
        explicit ProxySettings(SettingsPage *page);

    private:
        void refresh();
        void showPassword(bool visible);
        void apply(LocalProxy::Change change);
        void confirm(LocalProxy::Change change);
        bool eventFilter(QObject *watched, QEvent *event) override;

        SettingsRow *m_proxy;
        Switch *m_enabled;
        SettingsRow *m_auth;
        Switch *m_required;
        SettingsRow *m_warning;
        SettingsRow *m_login;
        SettingsRow *m_password;
        TextButton *m_reveal;
        SettingsRow *m_rotate;
        bool m_revealed = false;
    };
}
