#pragma once

#include "src/crown/ui/widgets/SettingsRow.h"

class QLabel;

namespace Crown::Ui {

    class TextButton;

    // «Адрес прокси» (#165): where programs reach the core's mixed inbound (HTTP and SOCKS5), from Throne's
    // inbound_address and inbound_socks_port, with «Скопировать». Follows changes of those settings and the random port a
    // launch picks. The one component for the local proxy's address: #170 shows it with every connection method and adds
    // the ready links.
    class ProxyAddressRow : public SettingsRow {
        Q_OBJECT

    public:
        explicit ProxyAddressRow(QWidget *parent = nullptr);

        // "127.0.0.1:2080"; empty when the mixed inbound is turned off (disable_mixed_inbound) or has no port.
        static QString CurrentAddress();

    private:
        void refresh();
        void copy();

        QLabel *m_address;
        TextButton *m_copy;
    };

}
