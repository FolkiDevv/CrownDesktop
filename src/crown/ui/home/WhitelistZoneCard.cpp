#include "src/crown/ui/home/WhitelistZoneCard.h"

#include <QHBoxLayout>
#include <QLabel>
#include <QTimer>
#include <QVBoxLayout>

#include "src/crown/connection/ConnectionModel.h"
#include "src/crown/modes/AutoMode.h"
#include "src/crown/ui/theme/SimpleTheme.h"
#include "src/crown/ui/widgets/FlowLayout.h"
#include "src/crown/ui/widgets/Buttons.h"
#include "src/crown/ui/widgets/Overlays.h"

namespace Crown::Ui {

    WhitelistZoneCard::WhitelistZoneCard(QWidget *parent) : Card(parent) {
        setClickable(false);
        setRadius(16);
        setTone(Tone::Warning);
        auto *row = contentLayout();
        row->setContentsMargins(14, 12, 14, 12);
        row->setSpacing(12);
        m_icon = new LineIcon(QStringLiteral("warn"), 22, this);
        row->addWidget(m_icon, 0, Qt::AlignTop);

        auto *texts = new QVBoxLayout;
        texts->setSpacing(2);
        m_title = MakeText(tr("You are outside the whitelist zone"), TextRole::Title, this);
        m_title->setWordWrap(true);
        m_text = MakeText({}, TextRole::Body, this);
        m_text->setWordWrap(true);
        texts->addWidget(m_title);
        texts->addWidget(m_text);

        auto *actions = new FlowLayout(nullptr);
        actions->setContentsMargins(0, 8, 0, 0);
        actions->setSpacing(8);
        // «Авто» first and filled: it turns the whitelists on by itself where they are.
        m_auto = new TextButton(tr("Use Intelligence"), TextButton::Style::Filled, this);
        m_smart = new TextButton(tr("Use Standard"), TextButton::Style::Text, this);
        connect(m_auto, &TextButton::clicked, this, [this] { leave(true); });
        connect(m_smart, &TextButton::clicked, this, [this] { leave(false); });
        actions->addWidget(m_auto);
        actions->addWidget(m_smart);
        texts->addLayout(actions);
        row->addLayout(texts, 1);

        connect(AutoMode::instance(), &AutoMode::stateChanged, this, &WhitelistZoneCard::refresh);
        connect(ConnectionModel::instance(), &ConnectionModel::phaseChanged, this, &WhitelistZoneCard::refresh);
        connect(SimpleTheme::instance(), &SimpleTheme::changed, this, &WhitelistZoneCard::refresh);
        // Once HomePage put it into its insertion point, which it hides while there is no warning.
        QTimer::singleShot(0, this, &WhitelistZoneCard::refresh);
    }

    void WhitelistZoneCard::leave(bool autoMode) {
        QString error;
        if (!AutoMode::instance()->leaveWhitelists(autoMode, &error) && !error.isEmpty()) Snackbar::Show(window(), error);
        refresh();
    }

    void WhitelistZoneCard::refresh() {
        const auto warning = AutoMode::instance()->zoneWarning();
        const bool show = warning != AutoMode::ZoneWarning::None;
        if (QWidget *focused = window()->focusWidget(); !show && focused != nullptr && isAncestorOf(focused)) focused->clearFocus();
        if (auto *slot = qobject_cast<ContentSlot *>(parentWidget())) slot->setVisible(show);
        setVisible(show);
        if (!show) return;
        m_text->setText(warning == AutoMode::ZoneWarning::Mode
                            ? tr("This network opens any sites, and the «Whitelists» mode is on. «Intelligence» turns the whitelists on by "
                                 "itself when they are needed.")
                            : tr("This network opens any sites, and a server for whitelists is chosen. «Intelligence» picks such a server by "
                                 "itself when the whitelists are needed."));
        // A reconnection in flight: the choice is on its way.
        const auto phase = ConnectionModel::instance()->phase();
        const bool idle = phase == ConnectionModel::Phase::Protected;
        m_auto->setEnabled(idle);
        m_smart->setEnabled(idle);
        m_icon->setColor(Colors().onWarningContainer);
    }

}
