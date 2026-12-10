#pragma once

#include "src/crown/ui/pages/Page.h"

namespace Crown::Ui {

    // «Серверы»: the servers task (#40) replaces the stub.
    class ServersPage : public Page {
        Q_OBJECT

    public:
        explicit ServersPage(QWidget *parent = nullptr);
    };

    // «Добавить» (#37): its content is FillAddPage in ui/import/ImportViews.cpp.
    class AddPage : public Page {
        Q_OBJECT

    public:
        explicit AddPage(QWidget *parent = nullptr);
    };

}
