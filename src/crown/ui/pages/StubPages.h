#pragma once

#include "src/crown/ui/pages/Page.h"

namespace Crown::Ui {

    // «Добавить» (#37): its content is FillAddPage in ui/import/ImportViews.cpp.
    class AddPage : public Page {
        Q_OBJECT

    public:
        explicit AddPage(QWidget *parent = nullptr);
    };

}
