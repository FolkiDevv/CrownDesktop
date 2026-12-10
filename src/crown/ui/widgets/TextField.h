#pragma once

#include <QLineEdit>

namespace Crown::Ui {

    // A Material 3 outlined text field for the simple interface's dialogs (renaming a server or a subscription).
    class TextField : public QLineEdit {
        Q_OBJECT

    public:
        explicit TextField(const QString &text = {}, QWidget *parent = nullptr);

    private:
        void applyTheme();
    };

}
