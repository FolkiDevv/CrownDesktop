#include "src/crown/ui/settings/SettingsSections.h"

#include <QAction>
#include <QButtonGroup>
#include <QRadioButton>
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
#include "include/engine/supervisor/CoreSupervisor.h"
#include "include/global/Configs.hpp"
#include "include/global/Utils.hpp"
#include "include/sys/AutoRun.hpp"
#include "include/ui/mainwindow.h"
#include "include/ui/utils/NativeFileDialog.h"
#include "src/crown/CrownSettings.h"
#include "src/crown/autoselector/AutoMemory.h"
#include "src/crown/connection/ConnectionModel.h"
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

        using Method = ConnectionMethod::Method;
        auto *methods = new QButtonGroup(page);
        const auto addMethod = [page, methods](Method id, const QString &title, const QString &detail) {
            auto *row = new SettingsRow(title, detail, page);
            auto *radio = new QRadioButton(row);
            radio->setAccessibleName(title);
            radio->setAccessibleDescription(detail);
            radio->setCursor(Qt::PointingHandCursor);
            methods->addButton(radio, static_cast<int>(id));
            row->setLeading(radio);
            row->setClickable(true);
            row->setFocusPolicy(Qt::NoFocus);
            connect(row, &SettingsRow::clicked, radio, &QRadioButton::click);
            connect(radio, &QRadioButton::clicked, row, [row, id] {
                if (ConnectionMethod::Current() != id) ConnectionMethod::Choose(id, row);
            });
            page->addRow(SettingsPage::Slot::ConnectionMethod, row);
            return row;
        };
        auto *tun = addMethod(Method::Tun, tr("Whole computer (TUN)"), {});
        tun->setObjectName(QLatin1String(ConnectionMethodRowName));
        addMethod(Method::SystemProxy, tr("System proxy"),
                  tr("+ Browsers can connect without administrator rights.\n− Games and voice calls may bypass the VPN."));
        addMethod(Method::ProxyOnly, tr("Proxy only"),
                  tr("+ Choose individual apps without changing system settings.\n− Enter the proxy address in each app manually."));
        const auto refresh = [tun, methods] {
            methods->button(static_cast<int>(ConnectionMethod::Current()))->setChecked(true);
            const auto description = tr("+ Games and calls work without configuring each app.") + QLatin1Char('\n') +
                (ConnectionMethod::ServiceAvailable() ? tr("− Routing rules apply to all apps.")
                                                      : tr("− Setting up TUN may require administrator rights."));
            tun->setSubtitle(description);
            methods->button(static_cast<int>(Method::Tun))->setAccessibleDescription(description);
        };
        refresh();
        connect(CrownSettings::instance(), &CrownSettings::changed, tun, [refresh](const QString &key) {
            if (key == ConnectionMethod::Key) refresh();
        });
        connect(Engine::host()->connection(), &Engine::ConnectionManager::statusChanged, tun, refresh);
        connect(Engine::host()->supervisor(), &Engine::CoreSupervisor::privilegeProbeRecovered, tun, refresh);
        // Also explains when the current method keeps the port closed.
        page->addRow(SettingsPage::Slot::ConnectionMethod, new ProxyAddressRow(page));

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
        page->addRow(SettingsPage::Slot::Startup, autostart);

        page->addRow(SettingsPage::Slot::Startup,
                     crownSettingsThroneSwitch(page, tr("Connect when Crown starts"), tr("The VPN turns on by itself as soon as Crown starts"),
                                               {QStringLiteral("remember_enable")},
                                               [] { return crownSettingsValues().remember_enable; },
                                               [](Configs::SettingsValues &values, bool on) { values.remember_enable = on; }));

        page->addRow(SettingsPage::Slot::Subscriptions,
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

    // ---- «Выбор сервера» ----

    void AutoSettings::AddRows(SettingsPage *page) {
        using AutoSelector::AutoMemory;
        auto *row = new SettingsRow(tr("«Auto» learns from experience"),
                                    tr("Remembers the server that worked in each network and the ones that froze. What it remembers stays on this "
                                       "device."),
                                    page);
        auto *learns = row->addSwitch(AutoMemory::Enabled());
        connect(learns, &Switch::toggled, row, [row](bool on) {
            CrownSettings::instance()->setValue(QString::fromLatin1(AutoMemory::Key), on);
            auto *model = ConnectionModel::instance();
            // The core takes the switch with a Start: a connection that runs is not dropped for it unasked.
            if (model->phase() != ConnectionModel::Phase::Protected || AutoMemory::Running() == on) return;
            Snackbar::Show(row, tr("This takes effect with the next connection."), tr("Reconnect"), [model] {
                const auto running = model->targetProfile();
                if (running != nullptr && model->phase() == ConnectionModel::Phase::Protected) model->reconnect(running->id);
            });
        });
        connect(CrownSettings::instance(), &CrownSettings::changed, learns, [learns](const QString &key) {
            if (key == QLatin1String(AutoMemory::Key)) learns->setChecked(AutoMemory::Enabled());
        });
        page->addRow(SettingsPage::Slot::Auto, row);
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

        auto *wifi = new SettingsRow(tr("Download updates on Wi-Fi"), tr("Only on unmetered Wi-Fi. You choose when to install."), page);
        auto *wifiSwitch = wifi->addSwitch(Crown::Update::Updater::WifiDownload());
        wifi->setEnabled(Crown::Update::Updater::AutoCheck());
        connect(wifiSwitch, &Switch::toggled, wifi, [](bool on) {
            CrownSettings::instance()->setValue(QString::fromLatin1(Crown::Update::Updater::WifiKey), on);
        });
        connect(CrownSettings::instance(), &CrownSettings::changed, wifi, [wifi, wifiSwitch](const QString &key) {
            if (key == QLatin1String(Crown::Update::Updater::WifiKey)) wifiSwitch->setChecked(Crown::Update::Updater::WifiDownload());
            if (key == QLatin1String(Crown::Update::Updater::AutoCheckKey)) wifi->setEnabled(Crown::Update::Updater::AutoCheck());
        });
        page->addRow(SettingsPage::Slot::Updates, wifi);

        // Throne's key, shared with the classic interface; until the user changes it, it follows the build (Updater).
        auto *beta = crownSettingsThroneSwitch(page, tr("Pre-release versions"), tr("Also offer versions of the preview channel"),
                                               {QStringLiteral("allow_beta_update")},
                                               [] { return crownSettingsValues().allow_beta_update; },
                                               [](Configs::SettingsValues &values, bool on) { values.allow_beta_update = on; });
        page->addRow(SettingsPage::Slot::Updates, beta);

        const bool preview = version.isEmpty() || version.contains(QLatin1Char('-'));
        const QString channel = preview ? tr("preview") : tr("stable");
        auto *footer = MakeText(version.isEmpty() ? tr("Crown development build · %1 channel").arg(channel)
                                                  : tr("Crown %1 · %2 channel").arg(version, channel),
                                TextRole::Sub, page);
        footer->setAlignment(Qt::AlignCenter);
        footer->setContentsMargins(0, 16, 0, 8);
        page->addRow(SettingsPage::Slot::Updates, footer);
    }

}
