#pragma once

#include <QColor>
#include <QIcon>
#include <QRectF>
#include <QString>

class QPainter;

// The line icons of the mockup (docs/design/desktop-mockup/index.html, table P): 24x24, stroke 2, round caps. Drawn
// with QPainter, so no SVG module is needed. To add one, copy its markup from the mockup into Icons.cpp.
namespace Crown::Ui::Icons {

    // Paints icon `name` into `box`, stroked in `color`; `filled` also fills it (the crown in the tray and title).
    void Paint(QPainter &painter, const QRectF &box, const QString &name, const QColor &color, bool filled = false);

    // For Qt widgets that take a QIcon (actions, menus); sharp at any device pixel ratio.
    QIcon Icon(const QString &name, const QColor &color, bool filled = false);

    bool Exists(const QString &name);

}
