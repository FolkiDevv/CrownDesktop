#include "src/crown/update/Updater.h"

#include <QCoreApplication>
#include "src/crown/update/Cache.h"
#include <QDir>
#include <QFile>
#include <QFileInfo>
#include <QProcess>
#include <QRegularExpression>
#include <QStandardPaths>
#include <QStorageInfo>
#include "src/crown/update/Wifi.h"
#include <QTimer>
#include <QUuid>
#include "include/engine/app/ExitController.h"
#include <QNetworkProxy>
#include "include/engine/Lifecycle.h"
#include "include/sys/KillSwitch.hpp"
#include "src/crown/api/CrownCall.h"
#include "src/crown/modes/AutoMode.h"

#include <algorithm>
#include <utility>

#include "NkrVersion.h"
#include "include/api/RPC.h"
#include "include/crown/api/CrownApi.h"
#include "include/engine/EngineEvents.h"
#include "include/engine/EngineHost.h"
#include "include/engine/services/SettingsService.h"
#include "include/global/Configs.hpp"
#include "include/global/HTTPRequestHelper.hpp"
#include "include/global/Utils.hpp"
#include "src/crown/CrownSettings.h"
#ifdef Q_OS_WIN
#include "src/crown/update/Installer.h"
#endif

namespace Crown::Update {

    namespace {

        // The first background check waits for the start to settle; then twice a day.
        constexpr int kCrownUpdateFirstCheckMs = 60 * 1000;
        constexpr int kCrownUpdateIntervalMs = 12 * 60 * 60 * 1000;
        // CrownSettings: the user changed allow_beta_update themselves, so the build's default no longer applies.
        constexpr auto kCrownUpdatePreviewChosenKey = "update_preview_chosen";
        // Where a release's files come from on GitHub: core/crown/update GitHub.DownloadURL, a v<version> tag.
        constexpr auto kCrownUpdateDownloadPrefix = "https://github.com/FolkiDevv/CrownDesktop/releases/download/v";
        constexpr auto kCrownUpdatePagePrefix = "https://github.com/FolkiDevv/CrownDesktop/releases/tag/v";
        constexpr auto kCrownUpdateDir = "update";

        // A build configured with -DCROWN_UPDATE_TEST_SOURCE=ON reads releases from CROWN_UPDATE_SOURCE, a local server
        // (core/crown/update TestSource): to try an update without publishing a release. Release builds never do.
        QString crownUpdateSource() {
#ifdef CROWN_UPDATE_TEST_SOURCE
            return qEnvironmentVariable("CROWN_UPDATE_SOURCE").trimmed();
#else
            return {};
#endif
        }

        // A direct connection exposes the public IP. Custom routing is
        // opaque to us, so only allow a bypass for managed, unrestricted modes.
        bool crownDirectAllowed() {
            const auto &settings = Configs::dataManager->settingsRepo;
            if (settings->kill_switch || settings->net_use_proxy || Sys::KillSwitch::BlocksAppTraffic()) return false;
            if (Engine::Lifecycle::RunningProfileId() < 0) return true;
            const auto inputs = AutoMode::CurrentInputs();
            return !inputs.whitelistServerSelected && (inputs.mode == "smart" || inputs.mode == "auto");
        }

        QString crownNextRoute(int profile, const QString &previous, const QString &failure, int status, QString *error,
                               const std::atomic_bool &cancelled, const std::string &checkId = {}) {
            if (cancelled) return {};
            crown::UpdateRouteRequest request;
            request.check_id = checkId;
            request.previous = previous.toStdString();
            request.failure = failure.toStdString();
            request.status = status;
            request.tunnel_available = profile >= 0;
            request.direct_allowed = crownDirectAllowed();
            crown::UpdateRouteResponse reply;
            if (!API::detail::Call(::API::defaultClient, "CrownNextUpdateRoute", request, reply, error)) return {};
            if (cancelled) return {};
            const auto route = QString::fromStdString(reply.route.value_or(""));
            if (route == "tunnel" && previous.isEmpty() && profile == Engine::Lifecycle::RunningProfileId()) return route;
            if (route == "direct" && profile == Engine::Lifecycle::RunningProfileId() && crownDirectAllowed()) {
                if (previous.isEmpty() && profile < 0) return QStringLiteral("system");
                if (previous == "tunnel" && profile >= 0) return route;
            }
            if (error->isEmpty()) *error = QCoreApplication::translate("Crown::Update::Updater", "No permitted route for updates");
            return {};
        }

        bool crownWifiEligible() {
#ifdef CROWN_UPDATE_TEST_SOURCE
            // Only a test build using a validated loopback release source can
            // simulate a network change on the Ethernet-only Windows stand.
            if (!crownUpdateSource().isEmpty() && qEnvironmentVariableIsSet("CROWN_UPDATE_TEST_WIFI_FILE")) {
                QFile state(qEnvironmentVariable("CROWN_UPDATE_TEST_WIFI_FILE"));
                return state.open(QIODevice::ReadOnly) && state.read(64).trimmed() == "wifi";
            }
#endif
            crown::UpdateNetworkResponse network;
            if (!API::detail::Call(::API::defaultClient, "CrownUpdateNetwork", crown::UpdateNetworkRequest{}, network, nullptr, 2000)) return false;
            const auto index = network.interface_index.value_or(0);
            return index && UnmeteredWifi(index, QString::fromStdString(network.interface_name.value_or("")));
        }

        QString crownDownload(const QString &url, const QString &relative, qint64 limit, const std::function<bool()> &allowed,
                              const std::atomic_bool &quitting, const std::function<void(qint64, qint64)> &progress) {
            QString error;
            const bool local = !crownUpdateSource().isEmpty();
            const int profile = Engine::Lifecycle::RunningProfileId();
            auto route = local ? QStringLiteral("direct") : crownNextRoute(profile, {}, {}, 0, &error, quitting);
            while (!route.isEmpty() && !quitting) {
                QNetworkProxy proxy(QNetworkProxy::NoProxy);
                if (route == "tunnel") {
                    if (RequestUsesMixedInbound(true, &error)) proxy = MixedInboundProxy();
                    else if (!error.isEmpty()) return error;
                    // With no mixed inbound only a running Tun captures the connection.
                } else if (!local && (route == "system" ? Engine::Lifecycle::RunningProfileId() >= 0
                                                        : Engine::Lifecycle::RunningProfileId() < 0 || !UpdateDirectProxy(&proxy))) {
                    return error.isEmpty() ? QCoreApplication::translate("Crown::Update::Updater", "No permitted route for updates") : error;
                }
                AssetAttempt attempt{&proxy, [&] { return (!allowed || allowed()) && !quitting; }, bool(allowed)};
                attempt.progress = progress;
                progress(0, 0);
                error = NetworkRequestHelper::DownloadAsset(url, relative, false, true, limit, &attempt);
                if (error.isEmpty() || route != "tunnel") break;
                const auto failure = attempt.status >= 400 ? QStringLiteral("http")
                    : attempt.networkFailure ? QStringLiteral("network") : QString();
                if (failure.isEmpty()) break;
                route = crownNextRoute(profile, route, failure, attempt.status, &error, quitting);
            }
            return error;
        }

        QString crownUpdateFileFor(const QString &platform) {
            if (platform == QLatin1String("windows-x64")) return QStringLiteral("Crown-Setup-windows-x64.exe");
            if (platform == QLatin1String("linux-x64")) return QStringLiteral("Crown-linux-x64.zip");
            if (platform == QLatin1String("macos-arm64")) return QStringLiteral("Crown-macos-arm64.zip");
            return {};
        }

        QString crownUpdateText(const std::optional<std::string> &value) {
            return QString::fromStdString(value.value_or(std::string()));
        }

        // What the core answered must name this platform's file of a FolkiDevv/CrownDesktop release (or of the test
        // source), with a SHA-256: the download is what runs as the installer.
        QString crownUpdateOfferProblem(const Offer &offer) {
            static const QRegularExpression sha256(QStringLiteral("^[0-9a-f]{64}$"));
            static const QRegularExpression version(QStringLiteral(R"(^\d+\.\d+\.\d+(-pre\.\d+)?$)"));
            if (!version.match(offer.version).hasMatch()) return QStringLiteral("the core offered the version «%1»").arg(offer.version);
            if (offer.file != crownUpdateFileFor(Updater::Platform())) return QStringLiteral("the core offered the file «%1»").arg(offer.file);
            if (!sha256.match(offer.sha256).hasMatch()) return QStringLiteral("the core offered no SHA-256");
            const auto source = crownUpdateSource();
            const QString root = source.endsWith('/') ? source.chopped(1) : source;
            const QString prefix = source.isEmpty() ? QString::fromLatin1(kCrownUpdateDownloadPrefix) : root + QStringLiteral("/download/v");
            const QString pagePrefix = source.isEmpty() ? QString::fromLatin1(kCrownUpdatePagePrefix) : root + QStringLiteral("/tag/v");
            if (offer.fileUrl != prefix + offer.version + QLatin1Char('/') + offer.file) {
                return QStringLiteral("the core offered the address «%1»").arg(offer.fileUrl);
            }
            // The page opens in the browser.
            if (offer.pageUrl != pagePrefix + offer.version) return QStringLiteral("the core offered the page «%1»").arg(offer.pageUrl);
            return {};
        }

        QString crownCachePath() {
            return Configs::GetBasePath() + QStringLiteral("/update/") + crownUpdateFileFor(Updater::Platform()) + QStringLiteral(".ready");
        }

        // Recreate readiness only from fresh release metadata. A writable
        // cache is never a source of versions, URLs, filenames or hashes.
        bool crownCacheMatches(const Offer &offer) {
            return PackageHash(crownCachePath(), offer.size) == offer.sha256;
        }

        // Without an installer of its own (Linux, macOS: FolkiDevv/CrownDesktop#80) the verified archive goes to the
        // downloads folder for the user to unpack, named with its version and never over a file already there.
        QString crownUpdateSaveToDownloads(const QString &path, const Offer &offer, QString *error) {
            QString dir = QStandardPaths::writableLocation(QStandardPaths::DownloadLocation);
            if (dir.isEmpty() || !QDir().mkpath(dir)) dir = QDir::homePath();
            const QFileInfo info(offer.file);
            const QString stem = info.completeBaseName() + QLatin1Char('-') + offer.version;
            const QString suffix = info.suffix().isEmpty() ? QString() : QLatin1Char('.') + info.suffix();
            QString target = dir + QLatin1Char('/') + stem + suffix;
            for (int n = 2; QFileInfo::exists(target); ++n) target = dir + QLatin1Char('/') + stem + QStringLiteral(" (%1)").arg(n) + suffix;
            // The data folder can be on another file system than the downloads: a copy then.
            if (!QFile::rename(path, target) && !QFile::copy(path, target)) {
                *error = QCoreApplication::translate("Crown::Update::Updater", "Could not save the update to %1").arg(QDir::toNativeSeparators(dir));
                QFile::remove(path);
                return {};
            }
            QFile::remove(path);
            return target;
        }

#ifndef Q_OS_WIN
        // core/crown/update RunInstall's exit codes: installed; a step failed and putting the old files back failed too.
        // Any other code (3: this user cannot write the installation) left the installation as it was.
        constexpr int kCrownInstallOk = 0;
        constexpr int kCrownInstallDamaged = 4;
        // core/crown/update RunRecover's exit codes: putting the old files back failed; the old files are back.
        constexpr int kCrownRecoverDamaged = 4;
        constexpr int kCrownRecoverRestored = 5;
        // Recovery is renames and a removal; one cut short goes on at the next start.
        constexpr int kCrownRecoverTimeoutMs = 2 * 60 * 1000;

        struct CrownInstallStep {
            int code = -1;
            QString output;
        };

        // Runs an update step of the core in a copy of ThroneCore made in dir: the copy is the user's, without the setuid
        // bit or the capabilities the core may have for TUN, and the steps refuse to run with them. timeoutMs -1 waits
        // as long as the step runs.
        CrownInstallStep crownUpdateRunCoreCopy(const QString &dir, const QStringList &arguments, int timeoutMs) {
            CrownInstallStep step;
            const QString copy = dir + QStringLiteral("/crown-update-installer");
            QFile::remove(copy);
            if (!QFile::copy(Configs::FindCoreRealPath(), copy) ||
                !QFile::setPermissions(copy, QFileDevice::ReadOwner | QFileDevice::WriteOwner | QFileDevice::ExeOwner)) {
                QFile::remove(copy);
                step.output = QStringLiteral("could not copy the core to %1").arg(copy);
                return step;
            }
            QProcess process;
            process.setProgram(copy);
            process.setArguments(arguments);
            process.setProcessChannelMode(QProcess::MergedChannels);
            process.start();
            if (!process.waitForStarted(30000)) {
                step.output = process.errorString();
            } else if (!process.waitForFinished(timeoutMs) && process.state() != QProcess::NotRunning) {
                process.kill();
                process.waitForFinished(5000);
                step.output = QStringLiteral("the step took too long and was stopped");
            } else {
                step.output = QString::fromLocal8Bit(process.readAll()).trimmed();
                step.code = process.exitStatus() == QProcess::NormalExit ? process.exitCode() : -1;
            }
            QFile::remove(copy);
            return step;
        }

        // Puts the verified archive over the installation at target (FolkiDevv/CrownDesktop#80). It checks the SHA-256
        // again, on the bytes it unpacks. No time limit: a step cut short would leave the installation half replaced
        // until the next start recovers it.
        CrownInstallStep crownUpdateInstallInPlace(const QString &archive, const Offer &offer, const QString &target) {
            return crownUpdateRunCoreCopy(QFileInfo(archive).absolutePath(),
                                          {QStringLiteral("--crown-update-install"), Updater::Platform(), QFileInfo(archive).absoluteFilePath(),
                                           offer.sha256, target},
                                          -1);
        }

        // What an installation cut short (power off, OOM) leaves next to what it replaces, with the names the core's step
        // gives (FolkiDevv/CrownDesktop#121): on Linux its stage and probe files in the installation, on macOS its stage
        // next to the bundle and a probe file in it.
        bool crownUpdateLeftovers(const QString &target) {
            const auto filter = QDir::AllEntries | QDir::Hidden | QDir::System | QDir::NoDotAndDotDot;
#ifdef Q_OS_MACOS
            return !QDir(QFileInfo(target).absolutePath()).entryList({QStringLiteral(".Crown-update-*")}, filter).isEmpty() ||
                   !QDir(target).entryList({QStringLiteral(".crown-update-probe-*")}, filter).isEmpty();
#else
            return !QDir(target).entryList({QStringLiteral(".crown-update-*")}, filter).isEmpty();
#endif
        }

        // At start, before anything else of the updater: an installation cut short is finished, when every name of the
        // update was in place, or rolled back (core/crown/update/recover.go). Returns true when the old files came back:
        // this process may run from the new ones and is to restart.
        bool crownUpdateRecover(const QString &dir) {
            const QString target = Updater::InstallTarget();
            if (target.isEmpty() || !crownUpdateLeftovers(target)) return false;
            MW_show_log(QStringLiteral("Crown update: an earlier update left files next to %1, recovering").arg(target));
            if (!QDir().mkpath(dir)) {
                MW_show_log(QStringLiteral("Crown update: could not create %1").arg(dir));
                return false;
            }
            const auto step = crownUpdateRunCoreCopy(dir, {QStringLiteral("--crown-update-recover"), Updater::Platform(), target}, kCrownRecoverTimeoutMs);
            if (!step.output.isEmpty()) MW_show_log(QStringLiteral("Crown update: %1").arg(step.output));
            if (step.code == kCrownRecoverDamaged) {
                MW_show_log(QStringLiteral("Crown update: the old files could not all be put back; the next start tries again"));
            } else if (step.code != kCrownRecoverRestored && step.code != 0) {
                MW_show_log(QStringLiteral("Crown update: recovery ended with code %1").arg(step.code));
            }
            return step.code == kCrownRecoverRestored;
        }
#endif

    }

    Updater *Updater::instance() {
        static auto *updater = new Updater;
        return updater;
    }

    Updater::Updater(QObject *parent) : QObject(parent) {
        connect(Engine::EngineEvents::instance(), &Engine::EngineEvents::settingsChanged, this, [this](const QStringList &keys) {
            if (!keys.contains(QStringLiteral("allow_beta_update"))) return;
            // What was found belongs to the other channel: the next check finds it again if this one offers it too.
            if (m_background) {
                m_background->changeChannel();
                m_channelChanged = true;
            }
            if (m_state == State::Idle && m_offer) {
                m_ready = m_autoOffer = false;
                QFile::remove(crownCachePath());
                m_offer.reset();
                emit stateChanged();
            }
            if (m_state == State::Checking) {
                m_channelChanged = true;
                cancelCheck();
            }
            const bool now = AllowPreview();
            if (m_appliedPreviewDefault.has_value() && *m_appliedPreviewDefault == now) {
                m_appliedPreviewDefault.reset();
                return;
            }
            m_appliedPreviewDefault.reset();
            CrownSettings::instance()->setValue(QString::fromLatin1(kCrownUpdatePreviewChosenKey), true);
        });
        connect(CrownSettings::instance(), &CrownSettings::changed, this, [this](const QString &key) {
            if (key == QLatin1String(AutoCheckKey)) {
                if (!AutoCheck() && !m_manualPending) cancelCheck();
                scheduleAuto();
            }
            if (key == QLatin1String(AutoCheckKey) || key == QLatin1String(WifiKey)) {
                if (m_background && (!AutoCheck() || !WifiDownload())) {
                    m_background->cancelAutomatic();
                }
                pollWifi();
            }
        });
    }

    QString Updater::Platform() {
#if defined(Q_OS_WIN) && defined(Q_PROCESSOR_X86_64)
        return QStringLiteral("windows-x64");
#elif defined(Q_OS_LINUX) && defined(Q_PROCESSOR_X86_64)
        return QStringLiteral("linux-x64");
#elif defined(Q_OS_MACOS) && defined(Q_PROCESSOR_ARM_64)
        return QStringLiteral("macos-arm64");
#else
        return {};
#endif
    }

    QString Updater::CurrentVersion() {
        return QStringLiteral(NKR_VERSION).trimmed();
    }

    bool Updater::Supported() {
        return !CurrentVersion().isEmpty() && !Platform().isEmpty();
    }

    bool Updater::PreviewBuild() {
        const auto version = CurrentVersion();
        return version.isEmpty() || version.contains(QLatin1Char('-'));
    }

    bool Updater::AllowPreview() {
        return Configs::dataManager->settingsRepo->allow_beta_update;
    }

    bool Updater::AutoCheck() {
        return CrownSettings::instance()->boolValue(QString::fromLatin1(AutoCheckKey), true);
    }

    bool Updater::WifiDownload() {
        return CrownSettings::instance()->boolValue(QString::fromLatin1(WifiKey), true);
    }

    void Updater::start() {
        if (m_started) return;
        m_started = true;
        const auto shutdown = [this] {
            m_quitting = true;
            if (m_autoTimer) m_autoTimer->stop();
            cancelCheck();
        };
        connect(Engine::host()->exitController(), &Engine::ExitController::shutdownStarted, this, shutdown);
        connect(QCoreApplication::instance(), &QCoreApplication::aboutToQuit, this, shutdown);
        // What an earlier update left: the installer that ran, or a download cut short. Only the known names, never the
        // folder: the data folder is the user's, a link there must not steer a recursive delete.
        const QString dir = Configs::GetBasePath() + QLatin1Char('/') + QLatin1String(kCrownUpdateDir) + QLatin1Char('/');
        if (const auto file = crownUpdateFileFor(Platform()); !file.isEmpty()) {
            QFile::remove(dir + file);
            QFile::remove(dir + file + QStringLiteral(".tmp"));
        }
        QFile::remove(dir + QStringLiteral("crown-update-installer"));
#ifndef Q_OS_WIN
        if (crownUpdateRecover(Configs::GetBasePath() + QLatin1Char('/') + QLatin1String(kCrownUpdateDir))) {
            // The old version is back in place: Crown restarts into it, and offers the update again.
            MW_show_log(QStringLiteral("Crown update: the update was cut short and is rolled back, restarting Crown"));
            QMetaObject::invokeMethod(
                this,
                [] {
                    if (!Engine::host()->requestExit(Engine::ExitReason::Restart)) {
                        MW_show_log(QStringLiteral("Crown update: Crown is closing, the next start runs the old version"));
                    }
                },
                Qt::QueuedConnection);
            return;
        }
#endif
        applyPreviewDefault();
        m_wifiTimer = new QTimer(this);
        m_wifiTimer->setSingleShot(true);
        connect(m_wifiTimer, &QTimer::timeout, this, &Updater::pollWifi);
        m_autoTimer = new QTimer(this);
        m_autoTimer->setSingleShot(true);
        connect(m_autoTimer, &QTimer::timeout, this, [this] {
            check(false);
            m_autoTimer->start(kCrownUpdateIntervalMs);
        });
        scheduleAuto();
    }

    void Updater::applyPreviewDefault() {
        if (CrownSettings::instance()->boolValue(QString::fromLatin1(kCrownUpdatePreviewChosenKey), false)) return;
        const bool wanted = PreviewBuild();
        if (AllowPreview() == wanted) return;
        m_appliedPreviewDefault = wanted;
        const auto error = Engine::SettingsService::Update([wanted](Configs::SettingsValues &values) { values.allow_beta_update = wanted; });
        if (error) {
            m_appliedPreviewDefault.reset();
            MW_show_log(QStringLiteral("Crown update: could not set the preview channel default: %1").arg(error->message));
        }
    }

    void Updater::scheduleAuto() {
        if (m_autoTimer == nullptr) return;
        if (!AutoCheck() || !Supported()) {
            m_autoTimer->stop();
            return;
        }
        // Turning the check back on counts as a start: the next check comes a minute later, then the interval.
        int delay = kCrownUpdateFirstCheckMs;
#ifdef CROWN_UPDATE_TEST_SOURCE
        if (!crownUpdateSource().isEmpty()) delay = 5000;
#endif
        if (!m_autoTimer->isActive()) m_autoTimer->start(delay);
    }

    void Updater::cancelCheck() {
        if (m_checkId.isEmpty() || m_checkCancelled.exchange(true)) return;
        // The worker is blocked in CheckUpdate. Cancel its HTTP context on
        // another RPC, scoped to this check even if a new one starts first.
        runOnNewThread([id = m_checkId.toStdString()] {
            crown::CancelUpdateCheckRequest request;
            request.check_id = id;
            crown::CancelUpdateCheckResponse reply;
            API::detail::Call(::API::defaultClient, "CrownCancelUpdateCheck", request, reply, nullptr, 2000);
        });
    }

    void Updater::check(bool manual) {
        if (m_quitting) return;
        if (manual) m_manualPending = true;
        if (m_state != State::Idle) {
            // A running check answers for this one too; a download or installation already acts on an offer, and the
            // callers do not ask then.
            if (m_state != State::Checking) m_manualPending = false;
            return;
        }
        if (!Supported()) {
            m_manualPending = false;
            emit checked(manual, false, tr("This build does not check for updates"));
            return;
        }
        m_checkCancelled = false;
        m_checkId = QUuid::createUuid().toString(QUuid::WithoutBraces);
        setState(State::Checking);
        crown::CheckUpdateRequest request;
        request.check_id = m_checkId.toStdString();
        request.current_version = CurrentVersion().toStdString();
        request.allow_preview = AllowPreview();
        request.platform = Platform().toStdString();
        if (const auto source = crownUpdateSource(); !source.isEmpty()) request.source = source.toStdString();
        runOnNewThread([this, request]() mutable {
            bool rpcOK = false;
            QString error;
            const int profile = Engine::Lifecycle::RunningProfileId();
            const auto id = request.check_id.value();
            auto route = request.source.value_or("").empty()
                ? crownNextRoute(profile, {}, {}, 0, &error, m_checkCancelled, id) : QStringLiteral("direct");
            crown::CheckUpdateResponse reply;
            while (!route.isEmpty() && !m_checkCancelled) {
                request.route = route.toStdString();
                reply = Crown::API::CheckUpdate(::API::defaultClient, &rpcOK, request, &error);
                if (!rpcOK || route != "tunnel" || reply.retryable_error.value_or("").empty()) break;
                rpcOK = false;
                error = crownUpdateText(reply.retryable_error);
                route = crownNextRoute(profile, route, QStringLiteral("network"), 0, &error, m_checkCancelled, id);
            }
            std::optional<Offer> offer;
            if (rpcOK && reply.found.value_or(false)) {
                offer = Offer{
                    .version = crownUpdateText(reply.version),
                    .preview = reply.preview.value_or(false),
                    .notes = crownUpdateText(reply.notes),
                    .pageUrl = crownUpdateText(reply.page_url),
                    .file = crownUpdateText(reply.file),
                    .fileUrl = crownUpdateText(reply.file_url),
                    .sha256 = crownUpdateText(reply.sha256),
                    .size = reply.size.value_or(0),
                };
                if (const auto problem = crownUpdateOfferProblem(*offer); !problem.isEmpty()) {
                    rpcOK = false;
                    error = problem;
                    offer.reset();
                }
            }
            const bool ready = rpcOK && offer && crownCacheMatches(*offer);
            if (rpcOK && !m_checkCancelled && !ready) QFile::remove(crownCachePath());
            QMetaObject::invokeMethod(this, [this, rpcOK, error, offer, ready] { finishCheck(rpcOK, error, offer, ready); }, Qt::QueuedConnection);
        });
    }

    void Updater::finishCheck(bool ok, const QString &error, const std::optional<Offer> &offer, bool ready) {
        m_checkId.clear();
        if (m_quitting) return;
        if (m_checkCancelled) {
            const bool changed = std::exchange(m_channelChanged, false);
            if (changed) {
                m_offer.reset();
                m_ready = m_autoOffer = false;
            }
            setState(State::Idle);
            // A manual click while cancellation drained still needs an answer.
            if (m_manualPending || (changed && AutoCheck())) check(m_manualPending);
            return;
        }
        const bool manual = std::exchange(m_manualPending, false);
        // A failed check keeps what an earlier one found: the release did not go away because GitHub did not answer.
        if (ok) {
            m_ready = ready;
            const bool same = m_offer && offer && m_offer->version == offer->version && m_offer->sha256 == offer->sha256;
            m_autoOffer = offer && (!manual || (same && m_autoOffer));
            if (!same || !manual) m_attempts = 0;
            m_offer = offer;
        }
        if (ok) {
            MW_show_log(offer ? QStringLiteral("Crown update: %1 is available").arg(offer->version)
                              : QStringLiteral("Crown update: %1 is the latest version").arg(CurrentVersion()));
        } else {
            MW_show_log(QStringLiteral("Crown update: the check failed: %1").arg(error));
        }
        setState(State::Idle);
        emit checked(manual, ok, error);
        pollWifi();
    }

    bool Updater::InstallsItself() {
#ifdef Q_OS_WIN
        return true;
#else
        // The core's step checks for itself; this decides what the offer says, and whether to try.
        const QString target = InstallTarget();
        if (target.isEmpty() || !QFileInfo(target).isWritable()) return false;
#ifdef Q_OS_MACOS
        // The bundle is swapped with one unpacked next to it.
        if (!QFileInfo(QFileInfo(target).absolutePath()).isWritable()) return false;
#endif
        return true;
#endif
    }

    QString Updater::InstallTarget() {
#if defined(Q_OS_LINUX) && !defined(NKR_CPP_USE_APPDATA) && !defined(NKR_CORE_IN_PATH)
        // Where the user unpacked the release zip. A distribution's package (appdata, a core on PATH) updates with the
        // distribution.
        return QCoreApplication::applicationDirPath();
#elif defined(Q_OS_MACOS)
        // Crown.app/Contents/MacOS: the bundle is two folders up, whatever the user named it.
        QDir bundle(QCoreApplication::applicationDirPath());
        if (!bundle.cdUp() || !bundle.cdUp() || !bundle.absolutePath().endsWith(QLatin1String(".app"))) return {};
        return bundle.absolutePath();
#else
        return {};
#endif
    }

    void Updater::pollWifi() {
        if (m_quitting || !m_wifiTimer || m_polling || !m_autoOffer || !m_offer || m_ready || m_attempts >= 3 ||
            m_state != State::Idle || !AutoCheck() || !WifiDownload()) return;
        m_wifiTimer->stop();
        m_polling = true;
        runOnNewThread([this] {
            const bool eligible = crownWifiEligible();
            QMetaObject::invokeMethod(this, [this, eligible] {
                m_polling = false;
                if (m_quitting || !m_autoOffer || !m_offer || m_ready || m_state != State::Idle || !AutoCheck() || !WifiDownload()) return;
                if (eligible) transfer(true);
                else m_wifiTimer->start(crownUpdateSource().isEmpty() ? 30000 : 2000);
            }, Qt::QueuedConnection);
        });
    }

    void Updater::install() {
        if (m_quitting) return;
        if (m_background) {
            // Join this transfer. Only an explicit install click lifts the
            // Wi-Fi restriction and may continue to the installer.
            m_background->requestInstall();
            return;
        }
        if (m_state != State::Idle || !m_offer || !Supported()) return;
        m_autoOffer = false;
        transfer(false);
    }

    void Updater::transfer(bool background) {
        const Offer offer = *m_offer;
        const bool cached = std::exchange(m_ready, false);
        if (background) m_background = std::make_shared<Prefetch>();
        setState(State::Downloading);
        MW_show_log(QStringLiteral("Crown update: %1 %2 of %3").arg(cached ? "verifying" : "downloading", offer.file, offer.version));
        runOnNewThread([this, offer, cached, token = m_background] {
            const QString dir = Configs::GetBasePath() + QLatin1Char('/') + QLatin1String(kCrownUpdateDir);
            const QString relative = QLatin1String(kCrownUpdateDir) + QLatin1Char('/') + offer.file;
            const QString path = dir + QLatin1Char('/') + offer.file;
            QString error;
            bool deferred = false;
            std::function<bool()> allowed;
            if (token) allowed = [&] {
                if (token->allowed(crownWifiEligible)) return true;
                deferred = true;
                return false;
            };
            if (!QDir().mkpath(dir)) {
                error = tr("Could not create the folder %1").arg(QDir::toNativeSeparators(dir));
            } else {
                QFile::remove(path);
                if (cached) {
                    if (QFileInfo(crownCachePath()).isSymLink() || !QFile::rename(crownCachePath(), path)) {
                        QFile::remove(crownCachePath());
                        error = tr("Could not read the download");
                    }
                } else {
                    const QStorageInfo storage(dir);
                    const auto limit = offer.size > 0 ? std::min(offer.size, MaxPackageBytes) : MaxPackageBytes;
                    if (token && (!storage.isReady() || !EnoughSpace(storage.bytesAvailable(), offer.size))) {
                        error = QStringLiteral("insufficient free space");
                    } else {
                        const auto progress = [this, size = offer.size](qint64 received, qint64 total) {
                            if (size > 0) total = size;
                            const int percent = total > 0 ? int(100.0 * qBound<qint64>(0, received, total) / total) : -1;
                            QMetaObject::invokeMethod(this, [this, percent] {
                                if (m_downloadPercent == percent) return;
                                m_downloadPercent = percent;
                                emit downloadProgressChanged();
                            }, Qt::QueuedConnection);
                        };
                        error = crownDownload(offer.fileUrl, relative, limit, allowed, m_quitting, progress);
                        QMetaObject::invokeMethod(this, [this] {
                            m_downloadPercent.reset();
                            emit downloadProgressChanged();
                        }, Qt::QueuedConnection);
                    }
                }
            }
            if (m_quitting) return;
            if (error.isEmpty()) {
                const auto size = QFileInfo(path).size();
                const auto sum = PackageHash(path, offer.size);
                if (offer.size > 0 && size != offer.size) {
                    error = tr("The download has %1 bytes instead of %2").arg(size).arg(offer.size);
                } else if (sum.isEmpty()) {
                    error = tr("Could not read the download");
                } else if (sum != offer.sha256) {
                    MW_show_log(QStringLiteral("Crown update: SHA-256 of %1 is %2, the version file of %3 says %4")
                                    .arg(offer.file, sum, offer.version, offer.sha256));
                    error = tr("The downloaded file does not match the checksum of the release");
                }
                if (!error.isEmpty()) QFile::remove(path);
            }
            if (m_quitting) return;
            if (token) {
                if (error.isEmpty()) {
                    if (token->cancelled() || !PublishPackage(path, crownCachePath())) {
                        QFile::remove(path);
                        error = QStringLiteral("could not cache update");
                    }
                }
                QMetaObject::invokeMethod(this, [this, deferred, error] { finishPrefetch(deferred, error); }, Qt::QueuedConnection);
                return;
            }
            QString result = path;
            bool installed = false;
            const bool installsItself = InstallsItself();
#ifndef Q_OS_WIN
            if (error.isEmpty() && installsItself) {
                const QString target = InstallTarget();
                MW_show_log(QStringLiteral("Crown update: %1 matches its SHA-256, installing it over %2").arg(path, target));
                QMetaObject::invokeMethod(this, [this] { setState(State::Installing); }, Qt::QueuedConnection);
                const auto step = crownUpdateInstallInPlace(path, offer, target);
                if (!step.output.isEmpty()) MW_show_log(QStringLiteral("Crown update: %1").arg(step.output));
                if (step.code == kCrownInstallOk) {
                    QFile::remove(path);
                    installed = true;
                } else {
                    // The installation is as it was (unless putting it back failed): the archive goes to the downloads
                    // folder, as for an installation this user cannot write.
                    MW_show_log(QStringLiteral("Crown update: not installed in place (code %1), saving the archive instead").arg(step.code));
                    result = crownUpdateSaveToDownloads(path, offer, &error);
                    if (step.code == kCrownInstallDamaged) {
                        // The step kept its stage: the next start puts the old files back (FolkiDevv/CrownDesktop#121).
                        // Unpacking the archive over Crown meanwhile would have that put the old files over the new ones.
                        if (!error.isEmpty()) MW_show_log(QStringLiteral("Crown update: %1").arg(error));
                        error = tr("Crown could not replace all of its files and could not put the old ones back. Restart Crown: at "
                                   "start it puts the old files back.");
                    }
                }
            }
#endif
            if (error.isEmpty() && !installsItself) result = crownUpdateSaveToDownloads(path, offer, &error);
            QMetaObject::invokeMethod(this, [this, result, error, installed] { finishDownload(result, error, installed); }, Qt::QueuedConnection);
        });
    }

    void Updater::finishPrefetch(bool deferred, const QString &error) {
        if (m_quitting) return;
        const auto completed = std::exchange(m_background, nullptr);
        if (std::exchange(m_channelChanged, false)) {
            QFile::remove(crownCachePath());
            m_offer.reset();
            m_autoOffer = false;
            const bool manual = completed->installRequested();
            setState(State::Idle);
            if (manual || AutoCheck()) check(manual);
            return;
        }
        m_ready = error.isEmpty();
        setState(State::Idle);
        if (completed->restart()) {
            // A click after cancellation can use an already published,
            // verified cache or start a fresh transfer once cleanup finished.
            install();
            return;
        }
        if (completed->joined()) {
            if (m_ready || deferred) install();
            else failInstall(error);
            return;
        }
        if (m_ready) {
            MW_show_log(QStringLiteral("Crown update: verified and ready to install"));
        } else if (AutoCheck() && WifiDownload()) {
            if (!deferred) ++m_attempts;
            if (m_attempts < 3) m_wifiTimer->start(deferred ? (crownUpdateSource().isEmpty() ? 30000 : 2000) : 60000 * m_attempts);
        }
    }

    void Updater::finishDownload(const QString &path, const QString &error, bool installed) {
        if (m_quitting) return;
        if (!error.isEmpty()) {
            failInstall(error);
            return;
        }
        if (installed) {
            // The files are new; this process runs from the old ones until it restarts, as the Windows installer does.
            MW_show_log(QStringLiteral("Crown update: installed, restarting Crown"));
            if (!Engine::host()->requestExit(Engine::ExitReason::Restart)) {
                // Crown is already closing: the next start is the new version.
                MW_show_log(QStringLiteral("Crown update: Crown is closing, the next start runs the update"));
                setState(State::Idle);
            }
            return;
        }
        MW_show_log(QStringLiteral("Crown update: %1 matches its SHA-256").arg(QDir::toNativeSeparators(path)));
#ifdef Q_OS_WIN
        setState(State::Installing);
        const auto started = Installer::Start(path, this, [this](const QString &failure) {
            failInstall(failure.isEmpty() ? tr("The update was installed, but not over this copy of Crown: start the installed Crown")
                                          : failure);
        });
        if (!started.isEmpty()) failInstall(started);
#else
        setState(State::Idle);
        emit saved(path);
#endif
    }

    void Updater::failInstall(const QString &error) {
        MW_show_log(QStringLiteral("Crown update: not installed: %1").arg(error));
        setState(State::Idle);
        emit installFailed(error);
    }

    void Updater::setState(State state) {
        if (m_state == state) return;
        m_state = state;
        emit stateChanged();
    }

}
