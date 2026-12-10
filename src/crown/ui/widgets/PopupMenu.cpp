#include "src/crown/ui/widgets/PopupMenu.h"

#include <QMenu>
#include <QPointer>
#include <QTimer>
#include <QWidget>

#include "src/crown/ui/theme/SimpleTheme.h"

namespace Crown::Ui::PopupMenu {

    void Show(QWidget *anchor, const QList<Item> &items) {
        if (anchor == nullptr || items.isEmpty()) return;
        const auto &c = Colors();
        // The window owns it: the rows of a page can be rebuilt while it is open, its anchor with them.
        QWidget *host = anchor->window();
        auto *menu = new QMenu(host);
        menu->setAttribute(Qt::WA_DeleteOnClose);
        menu->setAttribute(Qt::WA_TranslucentBackground);
        menu->setWindowFlags(menu->windowFlags() | Qt::FramelessWindowHint | Qt::NoDropShadowWindowHint);
        menu->setStyleSheet(QStringLiteral(R"(
QMenu { background: %1; border: 1px solid %2; border-radius: 12px; padding: 6px 0; }
QMenu::item { color: %3; font-size: 14px; padding: 9px 22px 9px 16px; background: transparent; }
QMenu::item:selected { background: %4; }
QMenu::item:disabled { color: %5; }
)")
                                .arg(c.containerHigh.name(), c.outlineVariant.name(), c.onSurface.name(), c.containerHighest.name(),
                                     c.onSurfaceVariant.name()));
        for (const auto &item : items) {
            auto *action = menu->addAction(item.text);
            const auto run = item.action;
            QObject::connect(action, &QAction::triggered, host, [run, host] {
                // After the menu closed, so a dialog the action opens takes the focus.
                if (run) QTimer::singleShot(0, host, run);
            });
        }
        const QPoint below = anchor->mapToGlobal(QPoint(anchor->width(), anchor->height()));
        menu->popup(QPoint(below.x() - menu->sizeHint().width(), below.y()));
    }

}
