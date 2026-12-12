#include "src/crown/ui/widgets/TextField.h"

#include "src/crown/ui/theme/SimpleTheme.h"

namespace Crown::Ui {

    TextField::TextField(const QString &text, QWidget *parent) : QLineEdit(text, parent) {
        setMinimumHeight(48);
        setMinimumWidth(280);
        applyTheme();
        connect(SimpleTheme::instance(), &SimpleTheme::changed, this, &TextField::applyTheme);
    }

    void TextField::applyTheme() {
        const auto &c = Colors();
        // Its own sheet outranks the window's ("QWidget { border: none; padding: 0 }").
        setStyleSheet(QStringLiteral("QLineEdit { color: %1; background: transparent; border: 1px solid %2; border-radius: 8px;"
                                     " padding: 0 12px; font-size: 15px; selection-background-color: %3; selection-color: %4; }"
                                     " QLineEdit:focus { border: 2px solid %5; padding: 0 11px; }")
                          .arg(c.onSurface.name(), c.outline.name(), c.primaryContainer.name(), c.onPrimaryContainer.name(),
                               c.primary.name()));
    }

}
