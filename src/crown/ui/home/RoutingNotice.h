#pragma once

#include "src/crown/ui/widgets/Card.h"

class QLabel;

namespace Crown::Ui {

    // The quiet notice on «Главная» while a service's rules do not apply (FolkiDevv/CrownDesktop#191, ADR 0012): a rule
    // set of the service did not download at the connection, so its traffic goes by the other rules until the core
    // downloads it by itself (Routing::RoutingSettings::unavailableServices). One line; a click opens «Маршрутизация»,
    // which marks the services. It hides its insertion point while every service's rules apply.
    class RoutingNotice : public Card {
        Q_OBJECT

    public:
        explicit RoutingNotice(QWidget *parent = nullptr);

    private:
        void refresh();

        LineIcon *m_icon;
        QLabel *m_text;
    };

}
