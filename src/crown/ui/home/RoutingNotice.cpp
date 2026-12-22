#include "src/crown/ui/home/RoutingNotice.h"

#include <QHBoxLayout>
#include <QLabel>
#include <QTimer>

#include "src/crown/connection/ConnectionModel.h"
#include "src/crown/routing/RoutingSettings.h"
#include "src/crown/ui/SimpleWindow.h"
#include "src/crown/ui/routing/RoutingPage.h"
#include "src/crown/ui/theme/SimpleTheme.h"
#include "src/crown/ui/widgets/Overlays.h"

namespace Crown::Ui {

    RoutingNotice::RoutingNotice(QWidget *parent) : Card(parent) {
        setRadius(16);
        setTone(Tone::Info);
        auto *row = contentLayout();
        row->setContentsMargins(14, 10, 14, 10);
        row->setSpacing(10);
        m_icon = new LineIcon(QStringLiteral("info"), 20, this);
        row->addWidget(m_icon, 0, Qt::AlignVCenter);
        m_text = MakeText({}, TextRole::Body, this);
        m_text->setWordWrap(true);
        row->addWidget(m_text, 1);

        connect(this, &Card::clicked, this, [this] {
            if (auto *window = qobject_cast<SimpleWindow *>(this->window())) {
                window->showSection(SimpleWindow::Section::Routing);
                window->routingPage()->openTab(RoutingPage::Tab::Services);
            }
        });
        auto *settings = Routing::RoutingSettings::instance();
        connect(settings, &Routing::RoutingSettings::availabilityChanged, this, &RoutingNotice::refresh);
        connect(settings, &Routing::RoutingSettings::servicesChanged, this, &RoutingNotice::refresh);
        connect(ConnectionModel::instance(), &ConnectionModel::phaseChanged, this, &RoutingNotice::refresh);
        connect(SimpleTheme::instance(), &SimpleTheme::changed, this, &RoutingNotice::refresh);
        // Once HomePage put it into its insertion point, which it hides while every rule applies.
        QTimer::singleShot(0, this, &RoutingNotice::refresh);
    }

    void RoutingNotice::refresh() {
        auto *settings = Routing::RoutingSettings::instance();
        const auto list = settings->services();
        QStringList titles;
        for (const auto &id : settings->unavailableServices()) {
            if (const auto *service = list.service(id)) titles << service->title;
        }
        const bool show = !titles.isEmpty() && ConnectionModel::instance()->phase() == ConnectionModel::Phase::Protected;
        if (QWidget *focused = window()->focusWidget(); !show && focused != nullptr && (focused == this || isAncestorOf(focused))) {
            focused->clearFocus();
        }
        if (auto *slot = qobject_cast<ContentSlot *>(parentWidget())) slot->setVisible(show);
        setVisible(show);
        if (!show) return;
        QString names = titles.mid(0, 3).join(QStringLiteral(", "));
        if (titles.size() > 3) names = tr("%1 and %2 more").arg(names).arg(titles.size() - 3);
        const QString text = titles.size() == 1
                                 ? tr("Rules of «%1» do not apply for now: their list did not download. Crown will retry by itself.").arg(names)
                                 : tr("Rules of some services do not apply for now: %1. Their lists did not download, Crown will retry by "
                                      "itself.")
                                       .arg(names);
        m_text->setText(text);
        setAccessibleName(text);
        m_icon->setColor(Colors().onSecondaryContainer);
    }

}
