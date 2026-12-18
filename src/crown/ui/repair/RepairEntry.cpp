#include "src/crown/ui/repair/RepairEntry.h"

#include <QHBoxLayout>
#include <QLabel>
#include <QPainter>
#include <QVBoxLayout>

#include "src/crown/ui/CrownUi.h"
#include "src/crown/ui/SimpleWindow.h"
#include "src/crown/ui/theme/SimpleTheme.h"
#include "src/crown/ui/widgets/Card.h"

namespace Crown::Ui {

    RepairEntry::RepairEntry(QWidget *parent) : Pressable(parent) {
        // Not Fixed: the height follows the texts wrapped in a narrow window (as Card).
        setSizePolicy(QSizePolicy::Preferred, QSizePolicy::Preferred);
        const QString title = tr("Something does not work?");
        const QString subtitle = tr("«Repair» finds the cause and fixes what it can");
        setAccessibleName(title);
        setAccessibleDescription(subtitle);

        auto *row = new QHBoxLayout(this);
        row->setContentsMargins(16, 16, 14, 16);
        row->setSpacing(14);
        m_wrench = new LineIcon(QStringLiteral("wrench"), 24, this);
        row->addWidget(m_wrench, 0, Qt::AlignVCenter);
        auto *texts = new QVBoxLayout;
        texts->setSpacing(1);
        m_title = MakeText(title, TextRole::Title, this);
        m_subtitle = MakeText(subtitle, TextRole::Sub, this);
        texts->addWidget(m_title);
        texts->addWidget(m_subtitle);
        row->addLayout(texts, 1);
        m_chevron = new LineIcon(QStringLiteral("chevR"), 22, this);
        row->addWidget(m_chevron, 0, Qt::AlignVCenter);

        connect(this, &Pressable::clicked, this, [] {
            if (auto *window = Window()) window->showRepair();
        });
        connect(SimpleTheme::instance(), &SimpleTheme::changed, this, &RepairEntry::applyColors);
        applyColors();
    }

    void RepairEntry::applyColors() {
        const auto &c = Colors();
        m_wrench->setColor(c.primary);
        m_chevron->setColor(c.onSurfaceVariant);
        update();
    }

    void RepairEntry::paintEvent(QPaintEvent *) {
        const auto &c = Colors();
        const QColor bg = isHovered() || isPressed() ? c.containerHigh : c.container;
        QPainter p(this);
        p.setRenderHint(QPainter::Antialiasing);
        p.setPen(QPen(c.outlineVariant, 1));
        p.setBrush(bg);
        p.drawRoundedRect(QRectF(rect()).adjusted(0.5, 0.5, -0.5, -0.5), 9, 9);
        paintFocusRing(p, rect(), 9);
    }

}
