#include "src/crown/ui/pages/SettingsPage.h"

#include <QEvent>
#include <QLabel>
#include <QPointer>
#include <QTimer>
#include <QVBoxLayout>

#include "src/crown/ui/CrownUi.h"
#include "src/crown/ui/advanced/ClassicScreens.h"
#include "src/crown/ui/repair/RepairEntry.h"  // #88
#include "src/crown/ui/settings/SettingsSections.h"  // #38
#include "src/crown/ui/settings/ProxySettings.h"
#include "src/crown/ui/settings/TelemetrySettings.h"  // #106
#include "src/crown/ui/telemetry/RemoteHistory.h"  // #105
#include "src/crown/ui/theme/SimpleTheme.h"
#include "src/crown/ui/widgets/Overlays.h"
#include "src/crown/ui/widgets/SettingsRow.h"
#include "src/crown/ui/widgets/Switch.h"

namespace {

    // A place in a group that rows go in front of; never shown itself.
    QWidget *crownSettingsAnchor(Crown::Ui::SettingsSection *section) {
        auto *anchor = new QWidget(section);
        anchor->setFixedSize(0, 0);
        anchor->hide();
        section->addRow(anchor);
        return anchor;
    }

}

namespace Crown::Ui {

    SettingsPage::SettingsPage(QWidget *parent) : Page(tr("Settings"), Placement::Left, parent) {
        column()->setSpacing(0);

        addTabs({tr("Connection"), tr("Application"), tr("Support"), tr("Advanced")});

        m_repairSlot = new QWidget(this);
        auto *repairLayout = new QVBoxLayout(m_repairSlot);
        repairLayout->setContentsMargins(0, 10, 0, 0);
        repairLayout->setSpacing(8);
        m_repairSlot->hide();
        column()->addWidget(m_repairSlot);

        m_connection = new SettingsSection(tr("Connection method"), this);
        m_connectionMethodAnchor = crownSettingsAnchor(m_connection);
        column()->addWidget(m_connection);

        m_proxy = new SettingsSection(tr("Local proxy"), this);
        column()->addWidget(m_proxy);

        m_auto = new SettingsSection(tr("Choosing a server"), this);
        column()->addWidget(m_auto);

        m_startup = new SettingsSection(tr("At startup"), this);
        column()->addWidget(m_startup);

        m_general = new SettingsSection(tr("General"), this);
        auto *themeRow = new SettingsRow(tr("Theme"), tr("Crown's crimson palette"), this);
        auto *theme = new SegmentedButton(themeRow);
        theme->setAccessibleName(tr("Theme"));
        theme->addOption(QStringLiteral("system"), tr("As in the system"));
        theme->addOption(QStringLiteral("light"), tr("Light"));
        theme->addOption(QStringLiteral("dark"), tr("Dark"));
        switch (SimpleTheme::instance()->mode()) {
            case ThemeMode::System: theme->setCurrent(QStringLiteral("system")); break;
            case ThemeMode::Light: theme->setCurrent(QStringLiteral("light")); break;
            case ThemeMode::Dark: theme->setCurrent(QStringLiteral("dark")); break;
        }
        connect(theme, &SegmentedButton::currentChanged, this, [](const QString &id) {
            SimpleTheme::instance()->setMode(id == QLatin1String("light") ? ThemeMode::Light
                                             : id == QLatin1String("dark") ? ThemeMode::Dark
                                                                           : ThemeMode::System);
        });
        themeRow->setTrailing(theme);
        m_general->addRow(themeRow);
        m_transferAnchor = crownSettingsAnchor(m_general);
        column()->addWidget(m_general);

        m_updates = new SettingsSection(tr("Updates"), this);
        m_updatesAnchor = crownSettingsAnchor(m_updates);
        column()->addWidget(m_updates);

        m_subscriptions = new SettingsSection(tr("Subscriptions"), this);
        column()->addWidget(m_subscriptions);

        m_telemetry = new SettingsSection(tr("Telemetry"), this);
        m_telemetryAnchor = crownSettingsAnchor(m_telemetry);
        m_telemetry->hide();
        column()->addWidget(m_telemetry);

        m_support = new SettingsSection(tr("Logs for support"), this);
        m_supportAnchor = crownSettingsAnchor(m_support);
        column()->addWidget(m_support);

        m_advanced = new SettingsSection(tr("Advanced"), this);
        m_classicRow = new SettingsRow(tr("Classic interface"),
                                       tr("Only when support asks you to. The next start opens the new interface again."), this);
        m_classicRow->setChevron(true);
        connect(m_classicRow, &SettingsRow::clicked, this, &SettingsPage::askClassic);
        m_advanced->addRow(m_classicRow);
        column()->addWidget(m_advanced);
        column()->addStretch(1);

        connect(this, &Page::tabChanged, this, [this](int index) {
            m_connection->setVisible(index == 0);
            m_proxy->setVisible(index == 0);
            m_auto->setVisible(index == 0);
            m_startup->setVisible(index == 0);
            m_subscriptions->setVisible(index == 1);
            m_general->setVisible(index == 1);
            m_updates->setVisible(index == 1);
            updateTelemetrySection();
            m_repairSlot->setVisible(index == 2 && m_repairSlot->layout()->count() > 0);
            m_support->setVisible(index == 2);
            m_advanced->setVisible(index == 3);
        });
        fillSlots();
        selectTab(0);
    }

    // Insertion points of the settings. Each task replaces only the "(free)" line under its own header, so parallel
    // PRs never touch the same lines; the headers stay as they are.
    void SettingsPage::fillSlots() {
        // #88 «Что-то не работает?»: Slot::Repair.
        addRow(Slot::Repair, new RepairEntry(this));
        // #38 «Способ подключения» and the switches of «Подключение»: Slot::ConnectionMethod.
        ConnectionSettings::AddRows(this);
        new ProxySettings(this);
        // ADR 0014 «Авто» учится на опыте: Slot::Auto.
        AutoSettings::AddRows(this);
        // #38 «Перенос на другой компьютер»: Slot::Transfer.
        TransferSettings::AddRows(this);
        // #38 «Обновления»: Slot::Updates.
        UpdateSettings::AddRows(this);
        // #39 Screens of the advanced mode: Slot::AdvancedScreens.
        ClassicScreens::AddRows(this);
        // #105 «Изменения администратора»: Slot::Telemetry, first in «Телеметрия».
        addRow(Slot::Telemetry, RemoteHistory::MakeRow(this));
        // #106 «Телеметрия» (what is sent, the state of sending) and «Поддержка» (the log): Slot::Telemetry, Slot::Support.
        TelemetrySettings::AddRows(this);
    }

    void SettingsPage::addRow(Slot slot, QWidget *row) {
        switch (slot) {
            case Slot::Repair:
                m_repairSlot->layout()->addWidget(row);
                m_repairSlot->setVisible(currentTab() == 2);
                break;
            case Slot::ConnectionMethod: m_connection->insertRow(row, m_connectionMethodAnchor); break;
            case Slot::LocalProxy: m_proxy->addRow(row); break;
            case Slot::Auto: m_auto->addRow(row); break;
            case Slot::Startup: m_startup->addRow(row); break;
            case Slot::Subscriptions: m_subscriptions->addRow(row); break;
            case Slot::Transfer: m_general->insertRow(row, m_transferAnchor); break;
            case Slot::Updates: m_updates->insertRow(row, m_updatesAnchor); break;
            case Slot::AdvancedScreens:
                m_advanced->insertRow(row, m_classicRow);
                break;
            case Slot::Telemetry:
                m_telemetry->insertRow(row, m_telemetryAnchor);
                m_telemetryRows << row;
                row->installEventFilter(this);
                updateTelemetrySection();
                break;
            case Slot::Support: m_support->insertRow(row, m_supportAnchor); break;
        }
    }

    bool SettingsPage::eventFilter(QObject *watched, QEvent *event) {
        if (event->type() == QEvent::ShowToParent || event->type() == QEvent::HideToParent) updateTelemetrySection();
        return Page::eventFilter(watched, event);
    }

    void SettingsPage::updateTelemetrySection() {
        bool shown = false;
        for (const auto &row : std::as_const(m_telemetryRows)) {
            if (row && !row->isHidden()) shown = true;
        }
        m_telemetry->setVisible(shown && currentTab() == 1);
    }

    void SettingsPage::reveal(Slot slot) {
        QWidget *group = nullptr;
        switch (slot) {
            case Slot::Repair: group = m_repairSlot; break;
            case Slot::ConnectionMethod: group = m_connection; break;
            case Slot::LocalProxy: group = m_proxy; break;
            case Slot::Auto: group = m_auto; break;
            case Slot::Startup: group = m_startup; break;
            case Slot::Subscriptions: group = m_subscriptions; break;
            case Slot::Transfer: group = m_general; break;
            case Slot::Updates: group = m_updates; break;
            case Slot::AdvancedScreens: group = m_advanced; break;
            case Slot::Telemetry: group = m_telemetry; break;
            case Slot::Support: group = m_support; break;
        }
        if (group == m_connection || group == m_proxy || group == m_startup) selectTab(0);
        else if (group == m_advanced) selectTab(3);
        else if (group == m_repairSlot || group == m_support) selectTab(2);
        else selectTab(1);
        // After the switch to this page has laid it out.
        QTimer::singleShot(0, this, [this, group = QPointer<QWidget>(group)] {
            if (group != nullptr) ensureWidgetVisible(group, 0, 0);
        });
    }

    void SettingsPage::askClassic() {
        auto *dialog = new InWindowDialog(this);
        dialog->setTitle(tr("Open the classic interface?"));
        dialog->addParagraph(tr("Use the classic interface only if support asked you to. Changing settings in it can break the "
                                "new interface for good: connection, modes and servers will stop working as they should."));
        dialog->addParagraph(tr("The choice is not remembered: the next start opens the new interface."));
        dialog->addButton(tr("Cancel"));
        dialog->addButton(tr("Open anyway"), [] { OpenClassic(); });
        dialog->open();
    }

}
