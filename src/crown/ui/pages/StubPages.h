#pragma once

#include "src/crown/ui/pages/Page.h"

namespace Crown::Ui {

    // «Серверы»: the servers task (#40) replaces the stub.
    class ServersPage : public Page {
        Q_OBJECT

    public:
        explicit ServersPage(QWidget *parent = nullptr);
    };

    // «Добавить»: the import task (#37) replaces the stub.
    class AddPage : public Page {
        Q_OBJECT

    public:
        explicit AddPage(QWidget *parent = nullptr);
    };

}
