#include "src/crown/ui/widgets/Icons.h"

#include <QHash>
#include <QIconEngine>
#include <QPainter>
#include <QPainterPath>
#include <QRegularExpression>
#include <QtMath>

namespace {

    // Copied verbatim from the mockup's table P (docs/design/desktop-mockup/index.html).
    const QHash<QString, QString> &crownIconMarkup() {
        static const QHash<QString, QString> markup{
            {"shield", R"(<path d="M12 2 3 6v5q0 7 9 11 9-4 9-11V6ZM8 12l3 3 5-6"/>)"},
            {"time", R"(<circle cx="12" cy="12" r="9"/><path d="M12 6v6l4 2"/>)"},
            {"home", R"(<path d="M3 10.5 12 3l9 7.5V20a1 1 0 0 1-1 1h-5v-6H9v6H4a1 1 0 0 1-1-1z"/>)"},
            {"globe", R"(<circle cx="12" cy="12" r="9"/><path d="M3 12h18"/><path d="M12 3c2.5 2.6 3.8 5.6 3.8 9s-1.3 6.4-3.8 9c-2.5-2.6-3.8-5.6-3.8-9S9.5 5.6 12 3z"/>)"},
            {"sliders", R"(<path d="M4 6h9M17 6h3M4 12h3M11 12h9M4 18h11M19 18h1"/><circle cx="15" cy="6" r="2"/><circle cx="9" cy="12" r="2"/><circle cx="17" cy="18" r="2"/>)"},
            {"plus", R"(<path d="M12 5v14M5 12h14"/>)"},
            {"power", R"(<path d="M12 2v10"/><path d="M18.4 6.6a9 9 0 1 1-12.77.04"/>)"},
            {"spark", R"(<path d="M12 3l1.8 4.9L19 9.7l-5.2 1.8L12 16.5l-1.8-5L5 9.7l5.2-1.8z"/><path d="M19 15v4M17 17h4"/>)"},
            {"route", R"(<circle cx="6" cy="19" r="2.5"/><circle cx="18" cy="5" r="2.5"/><path d="M8.5 19H17a3.5 3.5 0 0 0 0-7H7a3.5 3.5 0 0 1 0-7h8.5"/>)"},
            {"chevR", R"(<path d="m9 6 6 6-6 6"/>)"},
            {"chevD", R"(<path d="m6 9 6 6 6-6"/>)"},
            {"chevU", R"(<path d="m18 15-6-6-6 6"/>)"},
            {"warn", R"(<path d="M10.3 3.9 1.8 18a2 2 0 0 0 1.7 3h17a2 2 0 0 0 1.7-3L13.7 3.9a2 2 0 0 0-3.4 0z"/><path d="M12 9v4M12 17h.01"/>)"},
            {"info", R"(<circle cx="12" cy="12" r="9"/><path d="M12 11v5M12 8h.01"/>)"},
            {"refresh", R"(<path d="M21 12a9 9 0 1 1-2.64-6.36"/><path d="M21 3v6h-6"/>)"},
            {"edit", R"(<path d="m15 5 4 4M4 16 17 3q1-1 2 0l2 2q1 1 0 2L8 20l-5 1Z"/>)"},
            {"trash", R"(<path d="M3 6h18M9 6V3h6v3m-10 0 1 15h12l1-15M10 10v7m4-7v7"/>)"},
            {"share", R"(<circle cx="6" cy="12" r="3"/><circle cx="18" cy="5" r="3"/><circle cx="18" cy="19" r="3"/><path d="m9 11 6-4M9 13l6 4"/>)"},
            {"pulse", R"(<path d="M2 12h5l3-9 4 18 3-9h5"/>)"},
            {"support", R"(<path d="M3 14v-3a9 9 0 0 1 18 0v5q0 5-7 5h-2M3 12h4v6H5q-2 0-2-2Zm18 0h-4v6h3"/>)"},
            {"more", R"(<circle cx="12" cy="5" r="1"/><circle cx="12" cy="12" r="1"/><circle cx="12" cy="19" r="1"/>)"},
            {"clip", R"(<rect x="8" y="3" width="8" height="4" rx="1"/><path d="M16 5h2a2 2 0 0 1 2 2v12a2 2 0 0 1-2 2H6a2 2 0 0 1-2-2V7a2 2 0 0 1 2-2h2"/>)"},
            {"qr", R"(<rect x="3" y="3" width="7" height="7" rx="1"/><rect x="14" y="3" width="7" height="7" rx="1"/><rect x="3" y="14" width="7" height="7" rx="1"/><path d="M14 14h3v3M21 14v.01M14 21h.01M17 21h4v-4"/>)"},
            {"link", R"(<path d="M10 13a5 5 0 0 0 7.07 0l3-3a5 5 0 0 0-7.07-7.07l-1 1"/><path d="M14 11a5 5 0 0 0-7.07 0l-3 3a5 5 0 0 0 7.07 7.07l1-1"/>)"},
            {"file", R"(<path d="M14 3H6a2 2 0 0 0-2 2v14a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V9z"/><path d="M14 3v6h6"/>)"},
            {"wrench", R"(<path d="M14.7 6.3a4 4 0 0 0-5.4 5.4L3 18l3 3 6.3-6.3a4 4 0 0 0 5.4-5.4l-2.5 2.5-2.4-.6-.6-2.4z"/>)"},
            {"crown", R"(<path d="M3 8l4.5 4L12 5l4.5 7L21 8l-2 11H5z"/>)"},
            {"check", R"(<path d="m5 12 5 5 9-10"/>)"},
            {"minus", R"(<path d="M5 12h14"/>)"},
            {"plug", R"(<path d="M9 2v6M15 2v6M6 8h12v4a6 6 0 0 1-12 0zM12 18v4"/>)"},
            {"monitor", R"(<rect x="3" y="4" width="18" height="12" rx="2"/><path d="M8 20h8M12 16v4"/>)"},
            {"down", R"(<path d="M12 5v14M6 13l6 6 6-6"/>)"},
            {"up", R"(<path d="M12 19V5M6 11l6-6 6 6"/>)"},
            {"x", R"(<path d="M6 6l12 12M18 6 6 18"/>)"},
            // Not in the mockup (it has no screen with «Назад»): the arrow of "up"/"down" turned left.
            {"back", R"(<path d="M19 12H5M11 6l-6 6 6 6"/>)"},
        };
        return markup;
    }

    // SVG path data: M L H V C S Q T A Z, absolute and relative. Arcs ignore the x-axis rotation (the icons use none).
    class CrownSvgPathParser {
    public:
        explicit CrownSvgPathParser(const QString &d) : m_d(d) {}

        QPainterPath parse() {
            QChar cmd;
            while (skipSeparators()) {
                if (m_d.at(m_pos).isLetter()) {
                    cmd = m_d.at(m_pos++);
                    if (cmd == 'Z' || cmd == 'z') {
                        m_path.closeSubpath();
                        m_cur = m_start;
                        m_lastCtrl = m_cur;
                        continue;
                    }
                } else if (cmd.isNull()) {
                    break;
                }
                if (!command(cmd)) break;
                // Extra coordinates after M are implicit lines.
                if (cmd == 'M') cmd = 'L';
                else if (cmd == 'm') cmd = 'l';
            }
            return m_path;
        }

    private:
        bool skipSeparators() {
            while (m_pos < m_d.size() && (m_d.at(m_pos).isSpace() || m_d.at(m_pos) == ',')) m_pos++;
            return m_pos < m_d.size();
        }

        bool number(qreal &out) {
            if (!skipSeparators()) return false;
            static const QRegularExpression re(QStringLiteral(R"([-+]?(?:\d+\.?\d*|\.\d+)(?:[eE][-+]?\d+)?)"));
            const auto m = re.match(m_d, m_pos, QRegularExpression::NormalMatch, QRegularExpression::AnchorAtOffsetMatchOption);
            if (!m.hasMatch()) return false;
            out = m.captured(0).toDouble();
            m_pos += m.capturedLength(0);
            return true;
        }

        // An arc flag is one character, so "a9 9 0 11-12.77.04" reads as large=1, sweep=1.
        bool flag(bool &out) {
            if (!skipSeparators()) return false;
            const QChar c = m_d.at(m_pos);
            if (c != '0' && c != '1') return false;
            out = c == '1';
            m_pos++;
            return true;
        }

        bool point(bool rel, QPointF &out) {
            qreal x = 0, y = 0;
            if (!number(x) || !number(y)) return false;
            out = rel ? m_cur + QPointF(x, y) : QPointF(x, y);
            return true;
        }

        bool command(QChar cmd) {
            const bool rel = cmd.isLower();
            switch (cmd.toUpper().unicode()) {
                case 'M': {
                    QPointF p;
                    if (!point(rel, p)) return false;
                    m_path.moveTo(p);
                    m_cur = m_start = m_lastCtrl = p;
                    return true;
                }
                case 'L': {
                    QPointF p;
                    if (!point(rel, p)) return false;
                    lineTo(p);
                    return true;
                }
                case 'H': {
                    qreal x = 0;
                    if (!number(x)) return false;
                    lineTo(QPointF(rel ? m_cur.x() + x : x, m_cur.y()));
                    return true;
                }
                case 'V': {
                    qreal y = 0;
                    if (!number(y)) return false;
                    lineTo(QPointF(m_cur.x(), rel ? m_cur.y() + y : y));
                    return true;
                }
                case 'C': {
                    QPointF c1, c2, p;
                    if (!point(rel, c1) || !point(rel, c2) || !point(rel, p)) return false;
                    cubicTo(c1, c2, p);
                    return true;
                }
                case 'S': {
                    QPointF c2, p;
                    if (!point(rel, c2) || !point(rel, p)) return false;
                    cubicTo(m_cur * 2 - m_lastCtrl, c2, p);
                    return true;
                }
                case 'Q': {
                    QPointF c, p;
                    if (!point(rel, c) || !point(rel, p)) return false;
                    m_path.quadTo(c, p);
                    m_lastCtrl = c;
                    m_cur = p;
                    return true;
                }
                case 'T': {
                    QPointF p;
                    if (!point(rel, p)) return false;
                    const QPointF c = m_cur * 2 - m_lastCtrl;
                    m_path.quadTo(c, p);
                    m_lastCtrl = c;
                    m_cur = p;
                    return true;
                }
                case 'A': {
                    qreal rx = 0, ry = 0, rotation = 0;
                    bool large = false, sweep = false;
                    QPointF p;
                    if (!number(rx) || !number(ry) || !number(rotation) || !flag(large) || !flag(sweep) || !point(rel, p)) return false;
                    arcTo(qAbs(rx), qAbs(ry), large, sweep, p);
                    return true;
                }
                default:
                    return false;
            }
        }

        void lineTo(const QPointF &p) {
            m_path.lineTo(p);
            m_cur = m_lastCtrl = p;
        }

        void cubicTo(const QPointF &c1, const QPointF &c2, const QPointF &p) {
            m_path.cubicTo(c1, c2, p);
            m_lastCtrl = c2;
            m_cur = p;
        }

        // SVG 1.1 F.6.5: endpoint to centre parameterisation.
        void arcTo(qreal rx, qreal ry, bool large, bool sweep, const QPointF &p) {
            if (rx == 0 || ry == 0 || p == m_cur) {
                lineTo(p);
                return;
            }
            const qreal x1p = (m_cur.x() - p.x()) / 2, y1p = (m_cur.y() - p.y()) / 2;
            const qreal lambda = x1p * x1p / (rx * rx) + y1p * y1p / (ry * ry);
            if (lambda > 1) {
                rx *= qSqrt(lambda);
                ry *= qSqrt(lambda);
            }
            const qreal num = rx * rx * ry * ry - rx * rx * y1p * y1p - ry * ry * x1p * x1p;
            const qreal den = rx * rx * y1p * y1p + ry * ry * x1p * x1p;
            const qreal coef = (large != sweep ? 1 : -1) * qSqrt(qMax<qreal>(0, num / den));
            const qreal cxp = coef * rx * y1p / ry, cyp = -coef * ry * x1p / rx;
            const qreal cx = cxp + (m_cur.x() + p.x()) / 2, cy = cyp + (m_cur.y() + p.y()) / 2;
            const auto angle = [](qreal ux, qreal uy, qreal vx, qreal vy) { return qAtan2(ux * vy - uy * vx, ux * vx + uy * vy); };
            const qreal ux = (x1p - cxp) / rx, uy = (y1p - cyp) / ry, vx = (-x1p - cxp) / rx, vy = (-y1p - cyp) / ry;
            const qreal theta = angle(1, 0, ux, uy);
            qreal delta = angle(ux, uy, vx, vy);
            if (!sweep && delta > 0) delta -= 2 * M_PI;
            else if (sweep && delta < 0) delta += 2 * M_PI;
            // Qt measures angles counter-clockwise on screen, SVG clockwise.
            m_path.arcTo(QRectF(cx - rx, cy - ry, 2 * rx, 2 * ry), -qRadiansToDegrees(theta), -qRadiansToDegrees(delta));
            m_cur = m_lastCtrl = p;
        }

        QString m_d;
        qsizetype m_pos = 0;
        QPainterPath m_path;
        QPointF m_cur, m_start, m_lastCtrl;
    };

    qreal crownIconAttr(const QString &attrs, const QString &name) {
        const QRegularExpression re(QStringLiteral(R"re((?:^|\s)%1="([^"]*)")re").arg(name));
        return re.match(attrs).captured(1).toDouble();
    }

    const QPainterPath &crownIconPath(const QString &name) {
        static QHash<QString, QPainterPath> cache;
        auto it = cache.constFind(name);
        if (it != cache.constEnd()) return *it;
        QPainterPath path;
        static const QRegularExpression element(QStringLiteral(R"(<(path|circle|rect)\s([^>]*?)/?>)"));
        static const QRegularExpression dAttr(QStringLiteral(R"re((?:^|\s)d="([^"]*)")re"));
        auto elements = element.globalMatch(crownIconMarkup().value(name));
        while (elements.hasNext()) {
            const auto m = elements.next();
            const auto kind = m.captured(1);
            const auto attrs = m.captured(2);
            if (kind == QLatin1String("path")) {
                path.addPath(CrownSvgPathParser(dAttr.match(attrs).captured(1)).parse());
            } else if (kind == QLatin1String("circle")) {
                const qreal r = crownIconAttr(attrs, "r");
                path.addEllipse(QPointF(crownIconAttr(attrs, "cx"), crownIconAttr(attrs, "cy")), r, r);
            } else {
                const qreal rx = crownIconAttr(attrs, "rx");
                path.addRoundedRect(QRectF(crownIconAttr(attrs, "x"), crownIconAttr(attrs, "y"), crownIconAttr(attrs, "width"),
                                           crownIconAttr(attrs, "height")),
                                    rx, rx);
            }
        }
        return *cache.insert(name, path);
    }

    class CrownIconEngine : public QIconEngine {
    public:
        CrownIconEngine(QString name, QColor color, bool filled) : m_name(std::move(name)), m_color(color), m_filled(filled) {}

        void paint(QPainter *painter, const QRect &rect, QIcon::Mode mode, QIcon::State) override {
            QColor color = m_color;
            if (mode == QIcon::Disabled) color.setAlphaF(color.alphaF() * 0.38);
            const int side = qMin(rect.width(), rect.height());
            const QRectF box(rect.x() + (rect.width() - side) / 2.0, rect.y() + (rect.height() - side) / 2.0, side, side);
            Crown::Ui::Icons::Paint(*painter, box, m_name, color, m_filled);
        }

        QPixmap pixmap(const QSize &size, QIcon::Mode mode, QIcon::State state) override {
            return scaledPixmap(size, mode, state, 1.0);
        }

        QPixmap scaledPixmap(const QSize &size, QIcon::Mode mode, QIcon::State state, qreal scale) override {
            QPixmap pm(size * scale);
            pm.setDevicePixelRatio(scale);
            pm.fill(Qt::transparent);
            QPainter p(&pm);
            paint(&p, QRect(QPoint(0, 0), size), mode, state);
            return pm;
        }

        QIconEngine *clone() const override { return new CrownIconEngine(m_name, m_color, m_filled); }

    private:
        QString m_name;
        QColor m_color;
        bool m_filled;
    };

}

namespace Crown::Ui::Icons {

    void Paint(QPainter &painter, const QRectF &box, const QString &name, const QColor &color, bool filled) {
        const auto &path = crownIconPath(name);
        if (path.isEmpty()) return;
        painter.save();
        painter.setRenderHint(QPainter::Antialiasing);
        painter.translate(box.topLeft());
        painter.scale(box.width() / 24.0, box.height() / 24.0);
        QPen pen(color, 2.0, Qt::SolidLine, Qt::RoundCap, Qt::RoundJoin);
        painter.setPen(pen);
        painter.setBrush(filled ? QBrush(color) : Qt::NoBrush);
        painter.drawPath(path);
        painter.restore();
    }

    QIcon Icon(const QString &name, const QColor &color, bool filled) {
        return QIcon(new CrownIconEngine(name, color, filled));
    }

    bool Exists(const QString &name) {
        return crownIconMarkup().contains(name);
    }

}
