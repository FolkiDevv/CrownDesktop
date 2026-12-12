#include "src/crown/ui/modes/TrafficModeDialog.h"

#include <QCoreApplication>
#include <QHBoxLayout>
#include <QLabel>
#include <QPainter>
#include <QPainterPath>
#include <QPointer>
#include <QVBoxLayout>

#include "src/crown/ui/theme/SimpleTheme.h"
#include "src/crown/ui/widgets/Overlays.h"

namespace {

    // A rectangle with only the chosen outer corners rounded, as the rows of a settings group.
    QPainterPath crownModeRowShape(const QRectF &r, bool top, bool bottom) {
        constexpr qreal radius = 14;
        constexpr qreal small = 4;
        const qreal tr = top ? radius : small;
        const qreal br = bottom ? radius : small;
        QPainterPath path;
        path.moveTo(r.left() + tr, r.top());
        path.lineTo(r.right() - tr, r.top());
        path.quadTo(r.right(), r.top(), r.right(), r.top() + tr);
        path.lineTo(r.right(), r.bottom() - br);
        path.quadTo(r.right(), r.bottom(), r.right() - br, r.bottom());
        path.lineTo(r.left() + br, r.bottom());
        path.quadTo(r.left(), r.bottom(), r.left(), r.bottom() - br);
        path.lineTo(r.left(), r.top() + tr);
        path.quadTo(r.left(), r.top(), r.left() + tr, r.top());
        path.closeSubpath();
        return path;
    }

}

namespace Crown::Ui {

    TrafficModeOption::TrafficModeOption(const TrafficModes::Option &option, bool checked, QWidget *parent)
        : Pressable(parent), m_mode(option.mode), m_checked(checked) {
        auto *row = new QHBoxLayout(this);
        // The radio is painted in the left margin.
        row->setContentsMargins(46, 12, 14, 12);
        auto *texts = new QVBoxLayout;
        texts->setSpacing(1);
        texts->addWidget(MakeText(option.title, TextRole::Title, this));
        auto *description = MakeText(option.description, TextRole::Sub, this);
        description->setWordWrap(true);
        texts->addWidget(description);
        row->addLayout(texts, 1);
        setSizePolicy(QSizePolicy::Preferred, QSizePolicy::Minimum);
        setAccessibleName(option.title);
        setAccessibleDescription(option.description);
    }

    void TrafficModeOption::setRoundedCorners(bool top, bool bottom) {
        m_roundTop = top;
        m_roundBottom = bottom;
        update();
    }

    void TrafficModeOption::paintEvent(QPaintEvent *) {
        const auto &c = Colors();
        QPainter p(this);
        p.setRenderHint(QPainter::Antialiasing);
        p.setPen(Qt::NoPen);
        p.setBrush(isHovered() || isPressed() ? c.container : c.containerLow);
        p.drawPath(crownModeRowShape(QRectF(rect()), m_roundTop, m_roundBottom));

        // The mockup's .radio: a 20 px ring, filled with a 10 px dot when chosen.
        const QPointF centre(14 + 10, height() / 2.0);
        p.setBrush(Qt::NoBrush);
        p.setPen(QPen(m_checked ? c.primary : c.outline, 2));
        p.drawEllipse(centre, 9, 9);
        if (m_checked) {
            p.setPen(Qt::NoPen);
            p.setBrush(c.primary);
            p.drawEllipse(centre, 5, 5);
        }
        if (isKeyboardFocused()) {
            p.setPen(QPen(c.primary, 2));
            p.setBrush(Qt::NoBrush);
            p.drawPath(crownModeRowShape(QRectF(rect()).adjusted(1, 1, -1, -1), m_roundTop, m_roundBottom));
        }
    }

    void TrafficModeDialog::Open(QWidget *inWindow) {
        auto *modes = TrafficModes::instance();
        modes->refresh();
        const auto current = modes->current();

        auto *dialog = new InWindowDialog(inWindow);
        dialog->setTitle(QCoreApplication::translate("Crown::Ui::TrafficModeDialog", "Traffic mode"));

        auto *list = new QWidget(dialog);
        list->setAccessibleName(QCoreApplication::translate("Crown::Ui::TrafficModeDialog", "Traffic mode"));
        auto *rows = new QVBoxLayout(list);
        rows->setContentsMargins(0, 4, 0, 4);
        rows->setSpacing(2);
        const auto options = modes->options();
        TrafficModeOption *focus = nullptr;
        QPointer<QWidget> window = inWindow->window();
        for (qsizetype i = 0; i < options.size(); ++i) {
            auto *option = new TrafficModeOption(options[i], options[i].mode == current, list);
            option->setRoundedCorners(i == 0, i == options.size() - 1);
            rows->addWidget(option);
            if (options[i].mode == current || focus == nullptr) focus = option;
            QObject::connect(option, &Pressable::clicked, dialog, [dialog, window, mode = options[i].mode] {
                dialog->dismiss();
                QString error;
                if (!TrafficModes::instance()->select(mode, &error) && window != nullptr) Snackbar::Show(window, error);
            });
        }
        dialog->contentLayout()->addWidget(list);
        if (current == TrafficModes::Mode::Custom) dialog->addParagraph(TrafficModes::description(TrafficModes::Mode::Custom));
        dialog->addParagraph(QCoreApplication::translate("Crown::Ui::TrafficModeDialog",
                                                         "With the VPN on, «Auto» and «Smart» switch to each other without a reconnect; Crown reconnects to apply the other modes."));
        dialog->addButton(QCoreApplication::translate("Crown::Ui::TrafficModeDialog", "Done"));
        dialog->open(focus);
    }

    TrafficModeRow::TrafficModeRow(QWidget *parent) : SettingsRow(tr("Traffic mode"), {}, parent) {
        setChevron(true);
        connect(this, &SettingsRow::clicked, this, [this] { TrafficModeDialog::Open(this); });
        connect(TrafficModes::instance(), &TrafficModes::changed, this, &TrafficModeRow::refresh);
        refresh();
    }

    void TrafficModeRow::showEvent(QShowEvent *event) {
        SettingsRow::showEvent(event);
        TrafficModes::instance()->refresh();
    }

    void TrafficModeRow::refresh() {
        const auto mode = TrafficModes::instance()->current();
        setValue(TrafficModes::title(mode));
        setSubtitle(TrafficModes::description(mode));
    }

}
