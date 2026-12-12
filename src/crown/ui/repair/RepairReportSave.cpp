#include "src/crown/ui/repair/RepairReportSave.h"

#include <QCoreApplication>
#include <QDir>
#include <QFileDialog>
#include <QFileInfo>
#include <QNetworkInformation>
#include <QSaveFile>
#include <QStandardPaths>

#include "include/api/RPC.h"
#include "include/crown/api/CrownApi.h"
#include "include/crown/api/CrownTelemetryApi.h"
#include "include/global/Utils.hpp"
#include "include/sys/CoreDiagnostics.hpp"
#include "src/crown/connection/ConnectionModel.h"
#include "src/crown/modes/TrafficModes.h"
#include "src/crown/telemetry/SupportLog.h"
#include "src/crown/ui/repair/RepairPage.h"
#include "src/crown/ui/settings/ConnectionMethod.h"
#include "src/crown/ui/settings/TelemetrySettings.h"
#include "src/crown/ui/widgets/Overlays.h"

namespace {

    // The kind of the network as Android's report names it: ethernet, wifi, cellular, bluetooth; "none" without a
    // network, "unknown" where the system does not say. Main thread: the backend is loaded on first use.
    QString crownReportNetwork() {
        if (QNetworkInformation::instance() == nullptr) QNetworkInformation::loadBackendByFeatures(QNetworkInformation::Feature::TransportMedium);
        auto *info = QNetworkInformation::instance();
        if (info == nullptr) return QStringLiteral("unknown");
        if (info->supports(QNetworkInformation::Feature::Reachability) && info->reachability() == QNetworkInformation::Reachability::Disconnected) {
            return QStringLiteral("none");
        }
        QString kind = QStringLiteral("unknown");
        if (info->supports(QNetworkInformation::Feature::TransportMedium)) {
            switch (info->transportMedium()) {
                case QNetworkInformation::TransportMedium::Ethernet: kind = QStringLiteral("ethernet"); break;
                case QNetworkInformation::TransportMedium::WiFi: kind = QStringLiteral("wifi"); break;
                case QNetworkInformation::TransportMedium::Cellular: kind = QStringLiteral("cellular"); break;
                case QNetworkInformation::TransportMedium::Bluetooth: kind = QStringLiteral("bluetooth"); break;
                default: break;
            }
        }
        if (info->supports(QNetworkInformation::Feature::Metered) && info->isMetered()) kind += QStringLiteral(", metered");
        return kind;
    }

    QString crownReportVpn(Crown::ConnectionModel::Phase phase) {
        using Phase = Crown::ConnectionModel::Phase;
        switch (phase) {
            case Phase::Off: return QStringLiteral("off");
            case Phase::Connecting: return QStringLiteral("connecting");
            case Phase::Protected: return QStringLiteral("protected");
            case Phase::Reconnecting: return QStringLiteral("reconnecting");
            case Phase::Disconnecting: return QStringLiteral("disconnecting");
        }
        return QStringLiteral("unknown");
    }

    QString crownReportMode(Crown::TrafficModes::Mode mode) {
        using Mode = Crown::TrafficModes::Mode;
        switch (mode) {
            case Mode::Auto: return QStringLiteral("auto");
            case Mode::Smart: return QStringLiteral("smart");
            case Mode::Whitelist: return QStringLiteral("whitelist");
            case Mode::Custom: return QStringLiteral("custom");
        }
        return QStringLiteral("unknown");
    }

    // The state of the connection for the report; main thread.
    Crown::Repair::Report::ClientState crownReportClientState() {
        using Crown::Ui::ConnectionMethod::Method;
        return {
            .method = Crown::Ui::ConnectionMethod::Current() == Method::Tun ? QStringLiteral("tun") : QStringLiteral("proxy"),
            .mode = crownReportMode(Crown::TrafficModes::instance()->current()),
            .vpn = crownReportVpn(Crown::ConnectionModel::instance()->phase()),
            .network = crownReportNetwork(),
        };
    }

    QString crownReportDownloads() {
        const QString dir = QStandardPaths::writableLocation(QStandardPaths::DownloadLocation);
        return dir.isEmpty() || !QFileInfo(dir).isDir() ? QDir::homePath() : dir;
    }

}

namespace Crown::Ui {

    RepairReportSave *RepairReportSave::Attach(RepairPage *page, RunSource source) {
        return new RepairReportSave(page, std::move(source));
    }

    RepairReportSave::RepairReportSave(RepairPage *page, RunSource source) : QObject(page), m_page(page), m_source(std::move(source)) {
        using Crown::Telemetry::SupportLog;
        connect(page, &RepairPage::exportRequested, this, [this] { start(Purpose::Save); });
        connect(page, &RepairPage::supportRequested, this, [this] { start(Purpose::Send); });
        // Each run asks again: an own subscription may have come or gone since.
        connect(page, &RepairPage::startRequested, this, &RepairReportSave::checkSupport);
        auto *log = SupportLog::instance();
        page->setSupportBusy(log->busy());
        connect(log, &SupportLog::busyChanged, this, [this](bool busy) {
            if (m_page != nullptr) m_page->setSupportBusy(busy);
        });
        connect(log, &SupportLog::finished, this, [this](const SupportLog::Result &result) {
            // The log of «Настройки» answers there.
            if (result.reason != QLatin1String("repair") || m_page == nullptr) return;
            TelemetrySettings::ShowSendResult(m_page, result);
        });
        checkSupport();
    }

    void RepairReportSave::checkSupport() {
        if (m_checking) return;
        m_checking = true;
        runOnNewThread([self = QPointer<RepairReportSave>(this)] {
            bool ok = false;
            const auto status = Crown::API::Telemetry::Status(::API::defaultClient, &ok);
            // A core that does not answer (starting, restarting) offers nothing: the next run asks again.
            const bool enabled = ok && status.enabled.value_or(false);
            QMetaObject::invokeMethod(QCoreApplication::instance(), [self, enabled] {
                if (self == nullptr) return;
                self->m_checking = false;
                if (self->m_page != nullptr) self->m_page->setSupportAvailable(enabled);
            }, Qt::QueuedConnection);
        });
    }

    void RepairReportSave::start(Purpose purpose) {
        if (m_busy || m_page == nullptr) return;
        if (purpose == Purpose::Send && Crown::Telemetry::SupportLog::instance()->busy()) return;
        m_busy = true;
        m_purpose = purpose;
        m_page->setExportBusy(true);
        const auto run = m_source ? m_source() : Repair::Report::Run{};
        const auto state = crownReportClientState();
        // The answer goes to the application object and finds this one through a QPointer, on the main thread: the window
        // may be gone by then (Crown quitting during the up to 60 s export).
        runOnNewThread([self = QPointer<RepairReportSave>(this), run, state] {
            const auto request = Repair::Report::BuildRequest(run, state);
            bool rpcOK = false;
            QString error;
            const auto reply = Crown::API::RepairExport(::API::defaultClient, &rpcOK, request, &error);
            QByteArray archive;
            if (rpcOK && reply.archive.has_value()) {
                archive = QByteArray(reinterpret_cast<const char *>(reply.archive->data()), static_cast<qsizetype>(reply.archive->size()));
            }
            if (rpcOK && archive.isEmpty()) error = QStringLiteral("the core answered with no archive");
            const QString fileName = QString::fromStdString(reply.file_name.value_or(std::string()));
            QMetaObject::invokeMethod(QCoreApplication::instance(), [self, archive, fileName, error] {
                if (self != nullptr) self->built(archive, fileName, error);
            }, Qt::QueuedConnection);
        });
    }

    void RepairReportSave::built(const QByteArray &archive, const QString &fileName, const QString &error) {
        if (m_page == nullptr) return finish();
        if (!error.isEmpty() || archive.isEmpty()) {
            MW_show_log(QStringLiteral("Crown repair: the report was not made: %1").arg(error));
            Snackbar::Show(m_page, tr("Could not prepare the report"));
            return finish();
        }
        if (m_purpose == Purpose::Send) {
            // The answer comes through SupportLog::finished; a send of «Настройки» that started meanwhile wins.
            if (!Crown::Telemetry::SupportLog::instance()->startRepair(archive)) Snackbar::Show(m_page, tr("A log is already being sent to support"));
            return finish();
        }
        save(archive, fileName);
    }

    void RepairReportSave::save(const QByteArray &archive, const QString &fileName) {
        // Only a file name from the core, in a folder the user picks: the name can never point elsewhere.
        // Throne turns the native dialogs off (AA_DontUseNativeDialogs). A child of the simple window would take its style
        // sheet, which leaves Qt's file list black: no parent, modal for the application, placed over the window.
        QFileDialog dialog(nullptr, tr("Save report"), crownReportDownloads(), tr("ZIP archive (*.zip)"));
        dialog.setWindowModality(Qt::ApplicationModal);
        dialog.setWindowIcon(m_page->window()->windowIcon());
        dialog.adjustSize();
        dialog.move(m_page->window()->geometry().center() - dialog.rect().center());
        dialog.setAcceptMode(QFileDialog::AcceptSave);
        dialog.setFileMode(QFileDialog::AnyFile);
        dialog.setDefaultSuffix(QStringLiteral("zip"));
        dialog.selectFile(Repair::Report::SafeFileName(fileName));
        // The dialog runs its own event loop: the window may close under it.
        const QPointer<RepairReportSave> alive(this);
        const int answer = dialog.exec();
        if (alive == nullptr) return;
        if (answer != QDialog::Accepted || dialog.selectedFiles().isEmpty() || m_page == nullptr) return finish();
        const QString path = dialog.selectedFiles().constFirst();
        runOnNewThread([self = QPointer<RepairReportSave>(this), archive, path] {
            QString writeError;
            QSaveFile file(path);
            if (!file.open(QIODevice::WriteOnly) || file.write(archive) != archive.size() || !file.commit()) writeError = file.errorString();
            QMetaObject::invokeMethod(QCoreApplication::instance(), [self, path, writeError] {
                if (self != nullptr) self->written(path, writeError);
            }, Qt::QueuedConnection);
        });
    }

    void RepairReportSave::written(const QString &path, const QString &error) {
        if (m_page != nullptr) {
            if (error.isEmpty()) {
                Snackbar::Show(m_page, tr("Report saved"), tr("Show in folder"), [path] { Sys::CoreDiagnostics::showInFolder(path); });
            } else {
                MW_show_log(QStringLiteral("Crown repair: the report was not saved: %1").arg(error));
                Snackbar::Show(m_page, tr("Could not save the report: %1").arg(error));
            }
        }
        finish();
    }

    void RepairReportSave::finish() {
        m_busy = false;
        if (m_page != nullptr) m_page->setExportBusy(false);
    }

}
