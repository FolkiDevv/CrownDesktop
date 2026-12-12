#include "src/crown/ui/settings/SettingsSections.h"

#include <QAction>
#include <QCoreApplication>
#include <QDir>
#include <QLabel>
#include <QTimer>
#include <QVBoxLayout>

#include <cstdlib>

#include "NkrVersion.h"
#include "include/configs/sub/GroupUpdater.hpp"
#include "include/engine/EngineEvents.h"
#include "include/engine/EngineHost.h"
#include "include/engine/connection/ConnectionManager.h"
#include "include/engine/services/BackupArchive.h"
#include "include/engine/services/SettingsService.h"
#include "include/global/Configs.hpp"
#include "include/global/Utils.hpp"
#include "include/sys/AutoRun.hpp"
#include "include/ui/mainwindow.h"
#include "include/ui/utils/NativeFileDialog.h"
#include "src/crown/CrownSettings.h"
#include "src/crown/ui/pages/SettingsPage.h"
#include "src/crown/ui/settings/ConnectionMethod.h"
#include "src/crown/ui/settings/ProxyAddressRow.h"
#include "src/crown/ui/update/UpdateUi.h"
#include "src/crown/update/Updater.h"
#include "src/crown/ui/widgets/Overlays.h"
#include "src/crown/ui/widgets/SettingsRow.h"
#include "src/crown/ui/widgets/Switch.h"

namespace {

    // Throne keeps a disabled interval as its negative; under 30 minutes means the default, not a choice.
    constexpr int kCrownSettingsMinSubInterval = 30;
    constexpr int kCrownSettingsDailySubInterval = 1440;

    const Configs::SettingsValues &crownSettingsValues() {
        return *Configs::dataManager->settingsRepo;
    }

    // A switch row bound to a Throne setting: the edit runs through SettingsService, a refusal puts the switch back, and a
    // change made elsewhere (the classic interface, the API) moves it.
    Crown::Ui::SettingsRow *crownSettingsThroneSwitch(QWidget *parent, const QString &title, const QString &subtitle,
                                                      const QStringList &keys, bool (*read)(),
                                                      void (*write)(Configs::SettingsValues &, bool)) {
        auto *row = new Crown::Ui::SettingsRow(title, subtitle, parent);
        auto *sw = row->addSwitch(read());
        QObject::connect(sw, &Crown::Ui::Switch::toggled, row, [row, sw, read, write](bool on) {
            const auto error = Engine::SettingsService::Update([write, on](Configs::SettingsValues &values) { write(values, on); },
                                                                {.interactive = true});
            if (error) {
                Crown::Ui::Snackbar::Show(row, error->message);
                sw->setChecked(read());
            }
        });
        QObject::connect(Engine::EngineEvents::instance(), &Engine::EngineEvents::settingsChanged, row, [sw, keys, read](const QStringList &changed) {
            for (const auto &key : keys) {
                if (changed.contains(key)) {
                    sw->setChecked(read());
                    return;
                }
            }
        });
        return row;
    }

    QString crownSettingsVersion() {
        return QStringLiteral(NKR_VERSION).trimmed();
    }

}

namespace Crown::Ui {

    // ---- «Подключение» ----

    void ConnectionSettings::AddRows(SettingsPage *page) {
        // Once the window exists: the page is built inside its constructor.
        QTimer::singleShot(0, page, [] { ConnectionMethod::Install(); });

        auto *methodRow = new SettingsRow(tr("Connection method"), {}, page);
        methodRow->setObjectName(QLatin1String(ConnectionMethodRowName));
        auto *method = new SegmentedButton(methodRow);
        method->setAccessibleName(tr("Connection method"));
        method->addOption(ConnectionMethod::KeyOf(ConnectionMethod::Method::Tun), tr("Whole computer (TUN)"), QStringLiteral("monitor"));
        method->addOption(ConnectionMethod::KeyOf(ConnectionMethod::Method::SystemProxy), tr("System proxy"), QStringLiteral("globe"));
        method->addOption(ConnectionMethod::KeyOf(ConnectionMethod::Method::ProxyOnly), tr("Proxy only"), QStringLiteral("plug"));
        // #165: under the method, only with «Только прокси».
        auto *addressRow = new ProxyAddressRow(page);
        const auto refresh = [methodRow, method, addressRow] {
            const auto current = ConnectionMethod::Current();
            method->setCurrent(ConnectionMethod::KeyOf(current));
            addressRow->setVisible(current == ConnectionMethod::Method::ProxyOnly);
            if (current == ConnectionMethod::Method::SystemProxy) {
                methodRow->setSubtitle(tr("Browsers and programs that use the system proxy go through the VPN. Games and some "
                                          "programs go directly."));
                return;
            }
            if (current == ConnectionMethod::Method::ProxyOnly) {
                methodRow->setSubtitle(tr("Crown changes nothing in the system. Only the programs where you entered the proxy "
                                          "address go through the VPN."));
                return;
            }
            methodRow->setSubtitle(ConnectionMethod::ServiceAvailable()
                                       ? tr("All of the computer's traffic goes through the VPN. Works through the Crown service: "
                                            "connecting needs no administrator rights.")
                                       : tr("All of the computer's traffic goes through the VPN. Before the first connection Crown "
                                            "asks for administrator permission once."));
        };
        refresh();
        connect(method, &SegmentedButton::currentChanged, methodRow, [methodRow](const QString &id) {
            ConnectionMethod::Choose(ConnectionMethod::FromKey(id), methodRow);
        });
        connect(CrownSettings::instance(), &CrownSettings::changed, methodRow, [refresh](const QString &key) {
            if (key == ConnectionMethod::Key) refresh();
        });
        // A grant or a restarted core changes whether the service is there.
        connect(Engine::host()->connection(), &Engine::ConnectionManager::statusChanged, methodRow, refresh);
        methodRow->setTrailing(method);
        page->addRow(SettingsPage::Slot::ConnectionMethod, methodRow);
        page->addRow(SettingsPage::Slot::ConnectionMethod, addressRow);

        auto *autostart = new SettingsRow(tr("Start Crown when you sign in"), tr("The window will not open: Crown appears in the tray"), page);
        auto *autostartSwitch = autostart->addSwitch(AutoRun_IsEnabled());
        connect(autostartSwitch, &Switch::toggled, autostart, [autostart, autostartSwitch](bool on) {
            if (QString error; !AutoRun_SetEnabled(on, &error)) {
                autostartSwitch->setChecked(AutoRun_IsEnabled());
                Snackbar::Show(autostart, tr("Could not change the autostart: %1").arg(error));
                return;
            }
#ifdef Q_OS_MACOS
            // A login item starts the app without -tray (the Windows task and the Linux autostart entry pass it): start_minimal
            // keeps the window closed.
            Engine::SettingsService::Update([on](Configs::SettingsValues &values) { values.start_minimal = on; });
#endif
        });
        page->addRow(SettingsPage::Slot::ConnectionMethod, autostart);

        page->addRow(SettingsPage::Slot::ConnectionMethod,
                     crownSettingsThroneSwitch(page, tr("Connect when Crown starts"), tr("The VPN turns on by itself as soon as Crown starts"),
                                               {QStringLiteral("remember_enable")},
                                               [] { return crownSettingsValues().remember_enable; },
                                               [](Configs::SettingsValues &values, bool on) { values.remember_enable = on; }));

        page->addRow(SettingsPage::Slot::ConnectionMethod,
                     crownSettingsThroneSwitch(page, tr("Update subscriptions automatically"), tr("As the provider asks, otherwise once a day"),
                                               {QStringLiteral("sub_auto_update"), QStringLiteral("sub_respect_server_interval")},
                                               [] { return crownSettingsValues().sub_auto_update >= kCrownSettingsMinSubInterval; },
                                               [](Configs::SettingsValues &values, bool on) {
                                                   const int minutes = std::abs(values.sub_auto_update);
                                                   if (on) {
                                                       values.sub_auto_update = minutes >= kCrownSettingsMinSubInterval ? minutes : kCrownSettingsDailySubInterval;
                                                       values.sub_respect_server_interval = true;
                                                   } else {
                                                       values.sub_auto_update = -std::max(minutes, kCrownSettingsMinSubInterval);
                                                   }
                                               }));
    }

    // ---- «Перенос на другой компьютер» ----

    void TransferSettings::AddRows(SettingsPage *page) {
        auto *row = new SettingsRow(tr("Transfer to another computer"), tr("Save servers and settings to a backup or restore one"), page);
        row->setChevron(true);
        connect(row, &SettingsRow::clicked, row, [row] { ask(row); });
        page->addRow(SettingsPage::Slot::Transfer, row);
    }

    void TransferSettings::ask(QWidget *inWindow) {
        auto *dialog = new InWindowDialog(inWindow);
        dialog->setTitle(tr("Transfer to another computer"));
        dialog->addParagraph(tr("Save the servers, subscriptions and settings to a file, then restore it in Crown on the other "
                                "computer."));
        dialog->addParagraph(tr("The file holds the keys to your servers: do not share it."));
        const QPointer<QWidget> target(inWindow);
        dialog->addButton(tr("Close"));
        dialog->addButton(tr("Restore…"), [target] { if (target) restore(target); });
        dialog->addButton(tr("Save…"), [target] { if (target) save(target); }, TextButton::Style::Filled);
        dialog->open();
    }

    void TransferSettings::save(QWidget *inWindow) {
        Configs::BackupParts parts;
        parts.profiles = parts.routes = parts.settings = parts.otp = parts.ipLists = parts.icons = true;
        Engine::BackupArchive::Prepare(parts);
        const QString path = NativeFileDialog::getSaveFileName(inWindow->window(), tr("Save a backup"),
                                                               QDir::home().filePath(QStringLiteral("Crown-backup.thrbackup")),
                                                               tr("Crown backup (*.thrbackup)"));
        if (path.isEmpty()) return;
        if (const auto error = Engine::BackupArchive::Build(parts, path); !error.isEmpty()) {
            showError(inWindow, tr("Could not save the backup"), error);
            return;
        }
        Snackbar::Show(inWindow, tr("Backup saved: %1").arg(QDir::toNativeSeparators(path)));
    }

    void TransferSettings::restore(QWidget *inWindow) {
        const QString path = NativeFileDialog::getOpenFileName(inWindow->window(), tr("Restore a backup"), QDir::homePath(),
                                                               tr("Crown backup (*.thrbackup)"));
        if (path.isEmpty()) return;
        Engine::BackupArchive::Info info;
        if (const auto error = Engine::BackupArchive::Inspect(path, &info); !error.isEmpty()) {
            showError(inWindow, tr("Could not restore the backup"), error);
            return;
        }
        auto *dialog = new InWindowDialog(inWindow);
        dialog->setTitle(tr("Restore the backup?"));
        if (!info.createdAt.isEmpty()) {
            dialog->addParagraph(info.deviceName.isEmpty() ? tr("Saved %1.").arg(info.createdAt)
                                                           : tr("Saved %1 on «%2».").arg(info.createdAt, info.deviceName.left(60)));
        }
        dialog->addParagraph(tr("The servers and settings from the backup replace the current ones; this cannot be undone. The VPN "
                                "turns off, and Crown restarts to finish."));
        const QPointer<QWidget> target(inWindow);
        dialog->addButton(tr("Cancel"));
        dialog->addButton(tr("Restore"), [target, path, parts = info.available] {
            auto *connection = Engine::host()->connection();
            if (connection->runningSnapshot() != nullptr || connection->connectionState() != Engine::ConnectionState::Idle) {
                connection->stop(Engine::StopOptions{.block = true, .manual = true});
            }
            Engine::BackupArchive::ApplyResult result;
            if (const auto error = Engine::BackupArchive::Apply(path, parts, {}, &result); !error.isEmpty()) {
                if (target) showError(target, tr("Could not restore the backup"), error);
                return;
            }
            MW_dialog_message(MwMessage::RestartProgram, {});
        }, TextButton::Style::Filled);
        dialog->open();
    }

    void TransferSettings::showError(QWidget *inWindow, const QString &title, const QString &error) {
        auto *dialog = new InWindowDialog(inWindow);
        dialog->setTitle(title);
        // BackupArchive answers with the classic settings window's sources, which Throne's translation covers.
        dialog->addParagraph(QCoreApplication::translate("DialogBasicSettings", error.toUtf8().constData()));
        dialog->addButton(tr("OK"));
        dialog->open();
    }

    // ---- «Обновления» ----

    void UpdateSettings::AddRows(SettingsPage *page) {
        const QString version = crownSettingsVersion();
        auto *check = new SettingsRow(tr("Check for updates"), {}, page);
        // The subtitle follows the updater (#9); a click checks and answers.
        UpdateUi::BindRow(check);
        page->addRow(SettingsPage::Slot::Updates, check);

        auto *autoCheck = new SettingsRow(tr("Check automatically"), tr("When Crown starts and twice a day"), page);
        auto *autoSwitch = autoCheck->addSwitch(Crown::Update::Updater::AutoCheck());
        connect(autoSwitch, &Switch::toggled, autoCheck, [](bool on) {
            CrownSettings::instance()->setValue(QString::fromLatin1(Crown::Update::Updater::AutoCheckKey), on);
        });
        connect(CrownSettings::instance(), &CrownSettings::changed, autoSwitch, [autoSwitch](const QString &key) {
            if (key == QLatin1String(Crown::Update::Updater::AutoCheckKey)) autoSwitch->setChecked(Crown::Update::Updater::AutoCheck());
        });
        page->addRow(SettingsPage::Slot::Updates, autoCheck);

        // Throne's key, shared with the classic interface; until the user changes it, it follows the build (Updater).
        auto *beta = crownSettingsThroneSwitch(page, tr("Pre-release versions"), tr("Also offer versions of the preview channel"),
                                               {QStringLiteral("allow_beta_update")},
                                               [] { return crownSettingsValues().allow_beta_update; },
                                               [](Configs::SettingsValues &values, bool on) { values.allow_beta_update = on; });
        for (auto *row : {autoCheck, beta}) {
            row->setVisible(SettingsPage::AdvancedMode());
            connect(CrownSettings::instance(), &CrownSettings::changed, row, [row](const QString &key) {
                if (key == SettingsPage::AdvancedModeKey) row->setVisible(SettingsPage::AdvancedMode());
            });
        }
        page->addRow(SettingsPage::Slot::Updates, beta);

        const bool preview = version.isEmpty() || version.contains(QLatin1Char('-'));
        const QString channel = preview ? tr("preview") : tr("stable");
        auto *footer = MakeText(version.isEmpty() ? tr("Crown development build · %1 channel").arg(channel)
                                                  : tr("Crown %1 · %2 channel").arg(version, channel),
                                TextRole::Sub, page);
        footer->setAlignment(Qt::AlignCenter);
        footer->setContentsMargins(0, 16, 0, 8);
        // Below every section, above the page's closing stretch.
        page->column()->insertWidget(page->column()->count() - 1, footer);
    }

}
