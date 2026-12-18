#pragma once

#include <functional>

#include <QList>
#include <QString>

class QWidget;

namespace Crown::Ui {

    // The «⋯» menu of the simple interface: a Material 3 menu in the theme's colours under its anchor (a QMenu painted
    // by a style sheet of its own, since it is a window apart from the simple window's sheet).
    namespace PopupMenu {
        struct Item {
            QString text;
            std::function<void()> action;
            bool separate = false;
            bool enabled = true;
        };

        // Opens under anchor's bottom right corner; each action runs after the menu closed.
        void Show(QWidget *anchor, const QList<Item> &items);
    }

}
