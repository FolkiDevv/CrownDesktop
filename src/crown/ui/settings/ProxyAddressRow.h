#pragma once

#include <QList>

#include "src/crown/ui/widgets/PopupMenu.h"
#include "src/crown/ui/widgets/SettingsRow.h"

class QLabel;

namespace Crown::Ui {

    class TextButton;

    // «Адрес прокси»: where programs reach the core's mixed inbound (HTTP and SOCKS5), from Throne's inbound_address and
    // inbound_socks_port, with «Скопировать». Follows changes of those settings and the random port a launch picks. The one
    // component for the local proxy: #165 made it for «Только прокси»; #170 shows it with every connection method, copies
    // ready links from a menu, and says when the port asks for a login or is open to the local network. «Главная» opens the
    // same menu from its chips.
    class ProxyAddressRow : public SettingsRow {
        Q_OBJECT

    public:
        explicit ProxyAddressRow(QWidget *parent = nullptr);

        // "127.0.0.1:2080"; empty when the mixed inbound is off for this method or has no port.
        static QString CurrentAddress();
        static QString DisabledReason();

        // Whether other devices may reach the port (inbound_address is not a loopback one).
        static bool OpenToNetwork();

        // The copy menu under anchor: the HTTP link, the SOCKS5 link (both with the inbound's login and password when it asks
        // for them) and the address alone, then extra. Each item reads the settings when clicked; the login and password go
        // only to the clipboard, never to the screen. Nothing opens while the port is off.
        static void ShowCopyMenu(QWidget *anchor, const QList<PopupMenu::Item> &extra = {});

    private:
        void refresh();

        QLabel *m_address;
        TextButton *m_copy;
    };

}
