#include "src/crown/telemetry/TelemetryClient.h"

#include <chrono>
#include <future>
#include <thread>

#include <QDebug>
#include <QDir>
#include <QEvent>
#include <QFile>
#include <QFileInfo>
#include <QSaveFile>
#include <QSysInfo>
#include <QThread>
#include <QThreadPool>
#include <QTimer>

#include "include/api/RPC.h"
#include "include/configs/sub/GroupUpdater.hpp"
#include "include/crown/api/CrownTelemetryApi.h"
#include "include/database/GroupsRepo.h"
#include "include/engine/EngineEvents.h"
#include "include/engine/EngineHost.h"
#include "include/engine/app/ExitController.h"
#include "include/engine/supervisor/CoreSupervisor.h"
#include "include/global/Configs.hpp"
#include "include/global/DeviceDetailsHelper.hpp"

namespace {
    // CrownTelemetryExportState waits for a new revision at most this long per call (the core's cap).
    constexpr int kCrownTelemetryPollMs = 20000;
    // After a failed poll of a core still connected.
    constexpr unsigned long kCrownTelemetryRetryMs = 2000;
    // The exit waits for its send at most this long, then exports the state a last time.
    constexpr int kCrownTelemetryExitWaitMs = 5000;
    constexpr unsigned long kCrownTelemetryExitPollMs = 200;
    // A blob is at most 8 MiB (telemetry.proto); a bigger file is not one.
    constexpr qint64 kCrownTelemetryMaxStateBytes = 16LL * 1024 * 1024;
    // The groups are written in bursts (an import, a delete with its profiles): one SetDevice after the last.
    constexpr int kCrownTelemetryDeviceDelayMs = 500;
    // The OS version of TelemetrySetDeviceRequest: at most 64 bytes.
    constexpr qsizetype kCrownTelemetryMaxOsVersion = 64;

    // The core answers so while its telemetry is not built in (#96 not merged).
    bool crownTelemetryNotReady(const QString &error) {
        return error.contains(QLatin1String("telemetry: not ready"));
    }

    // Crown::API::detail::Call's text when the core did not answer at all (no reply, a timeout, no connection).
    bool crownTelemetryUnanswered(const QString &error) {
        return error.startsWith(QLatin1String("IPC call ")) || error == QLatin1String("the core is not running");
    }

    QString crownTelemetryOsVersion() {
#ifdef Q_OS_LINUX
        // The distribution says more than the kernel: "Ubuntu 24.04".
        QString version = QSysInfo::prettyProductName();
#else
        // "10.0.26200" on Windows, "15.2" on macOS.
        QString version = GetDeviceDetails().osVersion;
#endif
        QByteArray utf8 = version.toUtf8();
        if (utf8.size() > kCrownTelemetryMaxOsVersion) version = QString::fromUtf8(utf8.left(kCrownTelemetryMaxOsVersion)).trimmed();
        return version;
    }
} // namespace

namespace Crown::Telemetry {
    TelemetryClient *TelemetryClient::instance() {
        // Never destroyed: worker threads may still look at it while the process ends.
        static auto *client = new TelemetryClient;
        return client;
    }

    TelemetryClient::TelemetryClient(QObject *parent) : QObject(parent) {
        m_serial = new QThreadPool;
        m_serial->setMaxThreadCount(1);
        m_serial->setExpiryTimeout(-1);
        m_deviceTimer = new QTimer(this);
        m_deviceTimer->setSingleShot(true);
        m_deviceTimer->setInterval(kCrownTelemetryDeviceDelayMs);
        connect(m_deviceTimer, &QTimer::timeout, this, [this] {
            const quint64 gen = m_gen.load();
            if (m_restoredGen.load() != gen) return; // the restore of this core sends the device itself
            m_serial->start([this, gen] { sendDevice(gen, false); });
        });
    }

    void TelemetryClient::install(QObject *window) {
        if (m_installed) return;
        m_installed = true;
        m_path = QDir::current().absoluteFilePath(QString::fromLatin1(StatePath));
        m_window = window;
        if (window != nullptr) window->installEventFilter(this);

        auto *supervisor = Engine::host()->supervisor();
        connect(supervisor, &Engine::CoreSupervisor::rpcConnected, this, &TelemetryClient::onCoreConnected);
        connect(supervisor, &Engine::CoreSupervisor::stateChanged, this,
                [this](Engine::CoreState state) { onCoreStateChanged(static_cast<int>(state)); });
        // Before the core is stopped: the exit cause and the last export still reach it.
        connect(Engine::host()->exitController(), &Engine::ExitController::sessionPersisting, this, &TelemetryClient::onExit);

        auto *events = Engine::EngineEvents::instance();
        connect(events, &Engine::EngineEvents::groupsChanged, this, &TelemetryClient::scheduleDevice);
        connect(events, &Engine::EngineEvents::subscriptionNewGroup, this, &TelemetryClient::scheduleDevice);
        connect(events, &Engine::EngineEvents::settingsChanged, this, [this](const QStringList &keys) {
            // The effective HWID of every subscription follows these.
            if (keys.contains(QStringLiteral("sub_custom_hwid_params"))) scheduleDevice();
        });

        // The core may have connected before the window existed.
        if (::API::defaultClient != nullptr && ::API::defaultClient->IsConnected()) onCoreConnected();
    }

    bool TelemetryClient::isRestored() const {
        const quint64 gen = m_gen.load();
        return gen != 0 && m_restoredGen.load() == gen;
    }

    bool TelemetryClient::current(quint64 gen) const {
        return m_gen.load() == gen && !Configs::dataManager->settingsRepo->prepare_exit;
    }

    void TelemetryClient::onCoreStateChanged(int state) {
        // A core going away: whatever its calls still return must not reach the file. The new process connects after
        // this (rpcConnected), so a call of the old generation can never be answered by it unnoticed.
        if (state != static_cast<int>(Engine::CoreState::Connected)) ++m_gen;
    }

    void TelemetryClient::onCoreConnected() {
        if (Configs::dataManager->settingsRepo->prepare_exit) return;
        const quint64 gen = ++m_gen;
        m_serial->start([this, gen] { restore(gen); });
    }

    void TelemetryClient::scheduleDevice() {
        m_deviceTimer->start();
    }

    void TelemetryClient::trigger(const QString &reason) {
        const quint64 gen = m_gen.load();
        if (m_restoredGen.load() != gen) return;
        m_serial->start([this, gen, reason] {
            if (current(gen)) sendCause(gen, reason);
        });
    }

    bool TelemetryClient::sendCause(quint64 gen, const QString &reason) {
        // A core without sending (#100 not merged) answers "not ready": asked once per process, not on every show.
        if (m_causesOffGen.load() == gen) return false;
        bool ok = false;
        QString error;
        Crown::API::Telemetry::Trigger(::API::defaultClient, &ok, reason, &error);
        if (!ok && crownTelemetryNotReady(error)) m_causesOffGen = gen;
        else if (!ok) qWarning() << "telemetry: the cause" << reason << "was not taken:" << error;
        return ok;
    }

    bool TelemetryClient::eventFilter(QObject *watched, QEvent *event) {
        if (event->type() == QEvent::Show) trigger(QStringLiteral("foreground"));
        return QObject::eventFilter(watched, event);
    }

    QByteArray TelemetryClient::readState() const {
        QFile file(m_path);
        if (!file.exists()) return {};
        if (file.size() > kCrownTelemetryMaxStateBytes || !file.open(QIODevice::ReadOnly)) {
            qWarning() << "telemetry: the stored state is unreadable; starting empty";
            return {};
        }
        return file.readAll();
    }

    bool TelemetryClient::writeState(quint64 gen, const QByteArray &state) {
        std::lock_guard lock(m_fileMu);
        // Only the restored core's state: a fresh core's empty one would replace the stored queue.
        if (m_gen.load() != gen || m_restoredGen.load() != gen) return false;
        // A core without the backend's address keeps no state: no file for it.
        if (state.isEmpty() && !QFileInfo::exists(m_path)) return true;
        if (!QDir().mkpath(QFileInfo(m_path).absolutePath())) {
            qWarning() << "telemetry: no folder for the state";
            return false;
        }
        // A temporary file renamed over the old one: a crash leaves either the old state or the new one.
        QSaveFile file(m_path);
        if (!file.open(QIODevice::WriteOnly) || file.write(state) != state.size() || !file.commit()) {
            qWarning() << "telemetry: the state was not written:" << file.errorString();
            return false;
        }
        return true;
    }

    void TelemetryClient::restore(quint64 gen) {
        if (!current(gen)) return;
        bool ok = false;
        QString error;
        Crown::API::Telemetry::RestoreState(::API::defaultClient, &ok, readState(), &error);
        if (!ok) {
            if (crownTelemetryNotReady(error)) return; // a core without telemetry: nothing to store or send
            if (crownTelemetryUnanswered(error)) {
                // Not restored: nothing may be written over the file. The next core connection tries again.
                qWarning() << "telemetry: the core did not take the stored state:" << error;
                return;
            }
            // A broken or foreign blob, or a second call to the same process: the core's state stands, empty or not.
            qWarning() << "telemetry: the stored state was refused, the state starts empty:" << error;
        }
        if (!current(gen)) return;
        m_restoredGen = gen;
        sendDevice(gen, true);
        QMetaObject::invokeMethod(this, [this, gen] {
            if (m_restoredGen.load() != gen || m_gen.load() != gen) return;
            // A window shown before the core could take the cause.
            if (m_window != nullptr && m_window->property("visible").toBool()) trigger(QStringLiteral("foreground"));
            emit restored();
        }, Qt::QueuedConnection);
        std::thread([this, gen] { exportLoop(gen); }).detach();
    }

    void TelemetryClient::sendDevice(quint64 gen, bool afterRestore) {
        if (!current(gen)) return;
        const auto &groups = Configs::dataManager->groupsRepo;
        QStringList urls;
        QList<Subscription::RequestIdentity> identities;
        for (const int gid : groups->GetAllGroupIds()) {
            const auto group = groups->GetGroup(gid);
            if (group == nullptr) continue;
            const QString url = group->url.trimmed();
            if (url.isEmpty()) continue; // an ordinary group, not a subscription
            urls << url;
            identities << Subscription::ResolveIdentity(group.get());
        }

        bool ok = false;
        QString error;
        const auto own = Crown::API::Telemetry::IsOwn(::API::defaultClient, &ok, urls, &error);
        if (!ok) {
            if (!crownTelemetryNotReady(error)) qWarning() << "telemetry: own subscriptions not known:" << error;
            return;
        }

        crown::TelemetrySetDeviceRequest request;
        // The model the requests send in x-device-model: an own subscription's group may set its own.
        QString model = Subscription::ResolveIdentity(nullptr).device.model;
        bool ownModel = false;
        QSet<QString> ownUrls;
        for (qsizetype i = 0; i < urls.size(); ++i) {
            crown::TelemetrySubscription subscription;
            subscription.url = urls[i].toStdString();
            subscription.hwid = identities[i].device.hwid.toStdString();
            request.subscriptions.push_back(std::move(subscription));
            if (!own.value(i)) continue;
            ownUrls.insert(urls[i]);
            if (!ownModel) {
                model = identities[i].device.model;
                ownModel = true;
            }
        }
        request.app_version = QStringLiteral(NKR_VERSION).trimmed().toStdString();
        request.os_version = crownTelemetryOsVersion().toStdString();
        request.model = model.toStdString();
        Crown::API::Telemetry::SetDevice(::API::defaultClient, &ok, request, &error);
        if (!ok) {
            if (!crownTelemetryNotReady(error)) qWarning() << "telemetry: the device was not taken:" << error;
            return;
        }

        // A new own subscription is a cause to send now; the first device of a core process only sets the baseline.
        bool appeared = false;
        if (!afterRestore && m_ownKnown) {
            for (const auto &url : ownUrls) {
                if (!m_ownUrls.contains(url)) appeared = true;
            }
        }
        m_ownUrls = ownUrls;
        m_ownKnown = true;
        if (appeared && current(gen)) sendCause(gen, QStringLiteral("subscription"));
    }

    void TelemetryClient::exportLoop(quint64 gen) {
        qint64 known = 0;
        bool first = true;
        while (current(gen)) {
            bool ok = false;
            QString error;
            const auto state = Crown::API::Telemetry::ExportState(::API::defaultClient, &ok, known, first ? 0 : kCrownTelemetryPollMs, &error);
            if (!ok) {
                if (crownTelemetryNotReady(error)) return;
                QThread::msleep(kCrownTelemetryRetryMs);
                continue;
            }
            const qint64 revision = state.revision.value_or(0);
            if (!first && revision == known) continue;
            if (!writeState(gen, Crown::API::Telemetry::FromBytes(state.state))) {
                if (!current(gen)) return;
                QThread::msleep(kCrownTelemetryRetryMs);
                continue;
            }
            known = revision;
            first = false;
        }
    }

    bool TelemetryClient::SaveNow() {
        const quint64 gen = m_gen.load();
        if (m_restoredGen.load() != gen) return false;
        bool ok = false;
        QString error;
        const auto state = Crown::API::Telemetry::ExportState(::API::defaultClient, &ok, 0, 0, &error);
        if (!ok) {
            qWarning() << "telemetry: the state was not exported:" << error;
            return false;
        }
        return writeState(gen, Crown::API::Telemetry::FromBytes(state.state));
    }

    void TelemetryClient::onExit() {
        const quint64 gen = m_gen.load();
        if (m_restoredGen.load() != gen || ::API::defaultClient == nullptr || !::API::defaultClient->IsConnected()) return;
        // prepare_exit is set by now: the exit's own calls check the generation only.
        auto work = std::make_shared<std::packaged_task<void()>>([this, gen] {
            bool ok = false;
            QString error;
            const auto before = Crown::API::Telemetry::Status(::API::defaultClient, &ok, &error);
            if (ok && (before.enabled.value_or(false) || before.farewell.value_or(false))) {
                ok = sendCause(gen, QStringLiteral("exit"));
                // Until the send ends (delivered, failed or nothing left), at most 5 s.
                const auto deadline = std::chrono::steady_clock::now() + std::chrono::milliseconds(kCrownTelemetryExitWaitMs);
                while (ok && std::chrono::steady_clock::now() < deadline) {
                    QThread::msleep(kCrownTelemetryExitPollMs);
                    const auto now = Crown::API::Telemetry::Status(::API::defaultClient, &ok, &error);
                    if (!ok || now.pending_events.value_or(0) == 0 ||
                        now.last_delivery_t.value_or(0) != before.last_delivery_t.value_or(0) ||
                        now.last_failure_t.value_or(0) != before.last_failure_t.value_or(0)) {
                        break;
                    }
                }
            }
            if (m_gen.load() != gen) return;
            const auto state = Crown::API::Telemetry::ExportState(::API::defaultClient, &ok, 0, 0, &error);
            if (ok) writeState(gen, Crown::API::Telemetry::FromBytes(state.state));
        });
        auto done = work->get_future();
        std::thread([work] { (*work)(); }).detach();
        // The exit blocks here: never longer than the wait and a last export, whatever the core does.
        if (done.wait_for(std::chrono::milliseconds(kCrownTelemetryExitWaitMs + 2000)) != std::future_status::ready) {
            qWarning() << "telemetry: the exit's send did not end in time";
        }
    }
} // namespace Crown::Telemetry
