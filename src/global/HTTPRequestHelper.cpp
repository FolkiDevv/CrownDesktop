#include "include/global/HTTPRequestHelper.hpp"

#include <QNetworkProxy>
#include <QNetworkAccessManager>
#include <QNetworkReply>
#include <QNetworkRequest>
#include <QSslSocket>
#include <QTimer>
#include <QFile>
#include <QEventLoop>
#include <QMutex>
#include <QMutexLocker>
#include <QStringList>
#include <optional>



#include "include/engine/Lifecycle.h"
#include "include/global/Configs.hpp"
#include "include/global/LocalNetwork.hpp"
#include "include/sys/KillSwitch.hpp"

namespace Configs_network {
    namespace {
        constexpr int kDownloadAssetIdleTimeoutMs = 30000;
        constexpr int kDownloadAssetBatchBytes = 1024 * 1024;
        // QNetworkRequest's own default limit, for the redirects HttpGet follows itself.
        constexpr int kHttpGetMaxRedirects = 50;

        QMutex subscriptionMutex;
        QNetworkProxy subscriptionProxy;

        std::optional<QNetworkProxy> subscriptionRoute(bool mixed) {
            QMutexLocker lock(&subscriptionMutex);
            const auto &settings = Configs::dataManager->settingsRepo;
            if (settings->net_use_proxy || settings->kill_switch || Sys::KillSwitch::BlocksAppTraffic()) return std::nullopt;
            // Only the private Tun bridge or an explicit bypass of the mixed inbound can go direct.
            if (subscriptionProxy.type() == QNetworkProxy::Socks5Proxy) return subscriptionProxy;
            if (mixed && subscriptionProxy.type() == QNetworkProxy::NoProxy) return subscriptionProxy;
            return std::nullopt;
        }

        bool connectionFailed(const HTTPResponse &response) {
            if (response.status || response.redirected || response.tooLarge || !response.data.isEmpty()) return false;
            switch (response.networkError) {
                case QNetworkReply::ConnectionRefusedError:
                case QNetworkReply::RemoteHostClosedError:
                case QNetworkReply::HostNotFoundError:
                // getOnce never cancels except for the size limit (excluded above) and Qt's transfer timeout.
                case QNetworkReply::OperationCanceledError:
                case QNetworkReply::TimeoutError:
                case QNetworkReply::TemporaryNetworkFailureError:
                case QNetworkReply::NetworkSessionFailedError:
                case QNetworkReply::ProxyConnectionRefusedError:
                case QNetworkReply::ProxyConnectionClosedError:
                case QNetworkReply::ProxyNotFoundError:
                case QNetworkReply::ProxyTimeoutError:
                    return true;
                default:
                    return false;
            }
        }

        QMutex downloadProgressSinkMutex;
        NetworkRequestHelper::DownloadProgressSink downloadProgressSink;

        NetworkRequestHelper::DownloadProgressSink loadDownloadProgressSink() {
            QMutexLocker locker(&downloadProgressSinkMutex);
            return downloadProgressSink;
        }

        // The sink is looked up again on the main thread, so one cleared meanwhile is never called.
        void reportDownloadProgress(const DownloadProgressReport &report, bool show) {
            if (!loadDownloadProgressSink()) return;
            runOnUiThread([report, show] {
                if (const auto sink = loadDownloadProgressSink()) sink(report, show);
            });
        }
    } // namespace

    bool UpdateDirectProxy(QNetworkProxy *proxy) {
        const auto route = subscriptionRoute(true);
        if (!route) return false;
        *proxy = *route;
        return true;
    }

    void SetSubscriptionRoute(const QNetworkProxy &proxy) {
        QMutexLocker lock(&subscriptionMutex);
        subscriptionProxy = proxy;
    }

    QNetworkProxy MixedInboundProxy() {
        const auto &settings = Configs::dataManager->settingsRepo;
        QNetworkProxy p;
        p.setType(QNetworkProxy::HttpProxy);
        p.setHostName(LocalNetwork::InboundConnectHost());
        p.setPort(settings->inbound_socks_port);
        if (settings->inbound_auth) {
            p.setUser(settings->inbound_user);
            p.setPassword(settings->inbound_pass);
        }
        return p;
    }

    bool RequestUsesMixedInbound(bool useProxy, QString *error) {
        const auto &settings = Configs::dataManager->settingsRepo;
        const bool guarded = Sys::KillSwitch::BlocksAppTraffic();
        const bool proxyRequired = settings->net_use_proxy || useProxy || guarded;
        if (Engine::Lifecycle::RunningProfileId() < 0) {
            if (!proxyRequired) return false;
            *error = guarded ? QObject::tr("The kill switch blocks this request while no profile is running.")
                             : QObject::tr("Request with proxy but no profile started.");
            return false;
        }
        if (!proxyRequired && !settings->spmode_system_proxy) return false;
        if (!settings->disable_mixed_inbound) return true;
        if (!settings->spmode_vpn) *error = QObject::tr("Request with proxy but the mixed inbound is disabled and Tun mode is off.");
        return false;
    }

    void NetworkRequestHelper::SetDownloadProgressSink(DownloadProgressSink sink) {
        QMutexLocker locker(&downloadProgressSinkMutex);
        downloadProgressSink = std::move(sink);
    }

    HTTPResponse NetworkRequestHelper::HttpGet(const QString &url, bool useProxy) {
        HttpGetOptions options;
        options.useProxy = useProxy;
        return HttpGet(url, options);
    }

    HTTPResponse NetworkRequestHelper::HttpGet(const QString &url, const HttpGetOptions &options) {
        if (!QSslSocket::isProtocolSupported(options.tlsProtocol)) {
            return HTTPResponse{QObject::tr("The selected TLS version is not supported on this system.")};
        }
        QString proxyError;
        const bool mixed = RequestUsesMixedInbound(options.useProxy, &proxyError);
        if (!proxyError.isEmpty()) return HTTPResponse{proxyError};
        const auto fallback = options.subscription && !options.useProxy ? subscriptionRoute(mixed) : std::nullopt;
        auto result = getOnce(url, options, mixed ? MixedInboundProxy() : QNetworkProxy());
        if (fallback && connectionFailed(result) && fallback == subscriptionRoute(mixed)) {
            MW_show_log(QObject::tr("Subscription request through the tunnel failed. Retrying directly."));
            auto direct = getOnce(url, options, *fallback);
            if (!direct.error.isEmpty()) {
                direct.error = QObject::tr("Tunnel: %1. Direct: %2").arg(result.error, direct.error);
            } else if (!direct.data.isEmpty()) {
                MW_show_log(QObject::tr("Subscription downloaded directly."));
            }
            return direct;
        }
        return result;
    }

    HTTPResponse NetworkRequestHelper::getOnce(const QString &url, const HttpGetOptions &options, const QNetworkProxy &proxy) {
        const qint64 maxBytes = options.maxBytes;
        QNetworkAccessManager accessManager;
        accessManager.setTransferTimeout(10000);
        accessManager.setProxy(proxy);
        const bool insecure = Configs::dataManager->settingsRepo->net_insecure && !options.strictTls;
        // With hopHeaders the redirects are followed here, one request per hop, under the same rule as
        // NoLessSafeRedirectPolicy: http and https only, never from https to http.
        const bool manualRedirects = static_cast<bool>(options.hopHeaders);
        QUrl target(url);
        for (int redirects = 0;; ++redirects) {
            QNetworkRequest request;
            request.setUrl(target);
            request.setAttribute(QNetworkRequest::RedirectPolicyAttribute,
                                 manualRedirects ? QNetworkRequest::ManualRedirectPolicy : QNetworkRequest::NoLessSafeRedirectPolicy);
            request.setAttribute(QNetworkRequest::Http2AllowedAttribute, options.http2);
            request.setHeader(QNetworkRequest::KnownHeaders::UserAgentHeader,
                              options.userAgent.isEmpty() ? Configs::dataManager->settingsRepo->GetUserAgent() : options.userAgent);
            auto ssl = request.sslConfiguration();
            ssl.setProtocol(options.tlsProtocol);
            if (insecure) ssl.setPeerVerifyMode(QSslSocket::PeerVerifyMode::VerifyNone);
            request.setSslConfiguration(ssl);
            for (const auto &[name, value] : options.headers) request.setRawHeader(name, value);
            if (manualRedirects) {
                for (const auto &[name, value] : options.hopHeaders(target)) request.setRawHeader(name, value);
            }
            auto _reply = accessManager.get(request);
            bool redirected = redirects > 0;
            connect(_reply, &QNetworkReply::redirected, _reply, [&redirected] { redirected = true; });
            connect(_reply, &QNetworkReply::sslErrors, _reply, [insecure](const QList<QSslError> &errors) {
                QStringList error_str;
                for (const auto &err: errors) {
                    error_str << err.errorString();
                }
                MW_show_log(QString("SSL Errors: %1 %2").arg(error_str.join(","), insecure ? "(Ignored)" : ""));
            });
            QByteArray body;
            bool tooLarge = false;
            connect(_reply, &QNetworkReply::readyRead, _reply, [&] {
                if (body.isEmpty()) {
                    const auto expected = _reply->header(QNetworkRequest::ContentLengthHeader).toLongLong();
                    const qint64 reserveCap = maxBytes > 0 ? maxBytes : 256LL * 1024 * 1024;
                    if (expected > 0 && expected <= reserveCap) body.reserve(static_cast<qsizetype>(expected));
                }
                body += _reply->readAll();
                if (maxBytes > 0 && body.size() > maxBytes) {
                    tooLarge = true;
                    _reply->abort();
                }
            });
            QEventLoop loop;
            connect(_reply, &QNetworkReply::finished, &loop, &QEventLoop::quit);
            loop.exec();
            body += _reply->readAll();

            HTTPResponse result;
            result.redirected = redirected;
            result.header = _reply->rawHeaderPairs();
            result.status = _reply->attribute(QNetworkRequest::HttpStatusCodeAttribute).toInt();
            result.networkError = _reply->error();
            const QUrl location = _reply->attribute(QNetworkRequest::RedirectionTargetAttribute).toUrl();
            if (manualRedirects && !tooLarge && _reply->error() == QNetworkReply::NoError && result.status >= 300 &&
                result.status < 400 && location.isValid()) {
                _reply->deleteLater();
                const QUrl next = target.resolved(location);
                // As Qt's own policy: only http and https are followed (never file:, a UNC path on Windows).
                if (next.scheme() != QLatin1String("http") && next.scheme() != QLatin1String("https")) {
                    result.error = QObject::tr("Unsupported redirect");
                    result.networkError = QNetworkReply::ProtocolUnknownError;
                    return result;
                }
                if (target.scheme() == QLatin1String("https") && next.scheme() != QLatin1String("https")) {
                    result.error = QObject::tr("Insecure redirect");
                    result.networkError = QNetworkReply::InsecureRedirectError;
                    return result;
                }
                if (redirects >= kHttpGetMaxRedirects) {
                    result.error = QObject::tr("Too many redirects");
                    result.networkError = QNetworkReply::TooManyRedirectsError;
                    return result;
                }
                target = next;
                continue;
            }
            if (tooLarge) {
                result.tooLarge = true;
                result.error = QObject::tr("Response larger than %1 MB").arg(maxBytes / (1024 * 1024));
            } else {
                result.error = _reply->error() == QNetworkReply::NetworkError::NoError ? "" : _reply->errorString();
                result.data = std::move(body);
            }
            _reply->deleteLater();
            return result;
        }
    }

    QString NetworkRequestHelper::GetHeader(const QList<QPair<QByteArray, QByteArray>> &header, const QString &name) {
        const QByteArray needle = name.toLatin1();
        for (const auto &p: header) {
            if (p.first.compare(needle, Qt::CaseInsensitive) == 0) return p.second;
        }
        return {};
    }

    QString NetworkRequestHelper::DownloadAsset(const QString &url, const QString &fileName, bool useProxy, bool strictTls,
                                                qint64 maxBytes, AssetAttempt *attempt) {
        QNetworkRequest request;
        QNetworkAccessManager accessManager;
        accessManager.setTransferTimeout(kDownloadAssetIdleTimeoutMs);
        request.setUrl(url);
        QString proxyError;
        if (attempt) accessManager.setProxy(*attempt->proxy);
        else if (RequestUsesMixedInbound(useProxy, &proxyError)) accessManager.setProxy(MixedInboundProxy());
        else if (!proxyError.isEmpty()) return proxyError;
        request.setAttribute(QNetworkRequest::RedirectPolicyAttribute, QNetworkRequest::NoLessSafeRedirectPolicy);
        const bool insecure = Configs::dataManager->settingsRepo->net_insecure && !strictTls;
        if (insecure) {
            QSslConfiguration c;
            c.setPeerVerifyMode(QSslSocket::PeerVerifyMode::VerifyNone);
            request.setSslConfiguration(c);
        }

        if (attempt && attempt->allowed && !attempt->allowed()) return QStringLiteral("cancelled");
        auto _reply = accessManager.get(request);
        connect(_reply, &QNetworkReply::sslErrors, _reply, [insecure](const QList<QSslError> &errors) {
            QStringList error_str;
            for (const auto &err: errors) {
                error_str << err.errorString();
            }
            MW_show_log(QString("SSL Errors: %1 %2").arg(error_str.join(","), insecure ? "(Ignored)" : ""));
        });
        connect(_reply, &QNetworkReply::downloadProgress, _reply, [&](qint64 bytesReceived, qint64 bytesTotal)
        {
            if (attempt && attempt->progress) attempt->progress(bytesReceived, bytesTotal);
            if (!attempt || !attempt->background) reportDownloadProgress(DownloadProgressReport{fileName, bytesReceived, bytesTotal}, true);
        });

        const auto filePath = Configs::GetBasePath() + "/" + fileName;
        QFile tmp(filePath + ".tmp");
        QByteArray batch;
        qint64 written = 0;
        bool openFailed = false;
        bool writeFailed = false;
        bool tooLarge = false;
        const auto drain = [&](qint64 least) {
            const int status = _reply->attribute(QNetworkRequest::HttpStatusCodeAttribute).toInt();
            if (openFailed || writeFailed || tooLarge || (status != 0 && (status < 200 || status >= 300))) return;
            while (_reply->bytesAvailable() >= least) {
                if (!tmp.isOpen() && !tmp.open(QIODevice::WriteOnly | QIODevice::Truncate | QIODevice::Unbuffered)) {
                    openFailed = true;
                    _reply->abort();
                    return;
                }
                if (batch.isEmpty()) batch.resize(kDownloadAssetBatchBytes);
                const qint64 n = _reply->read(batch.data(), batch.size());
                if (n <= 0) return;
                if (maxBytes > 0 && written + n > maxBytes) {
                    tooLarge = true;
                    _reply->abort();
                    return;
                }
                if (tmp.write(batch.constData(), n) != n) {
                    writeFailed = true;
                    _reply->abort();
                    return;
                }
                written += n;
            }
        };
        connect(_reply, &QNetworkReply::readyRead, _reply, [&] { drain(kDownloadAssetBatchBytes); });
        QEventLoop loop;
        connect(_reply, &QNetworkReply::finished, &loop, &QEventLoop::quit);
        QTimer eligibility;
        bool interrupted = false;
        if (attempt && attempt->allowed) {
            connect(&eligibility, &QTimer::timeout, &loop, [&] {
                if (!attempt->allowed()) {
                    interrupted = true;
                    _reply->abort();
                }
            });
            eligibility.start(1000);
        }
        loop.exec();
        eligibility.stop();
        if (!attempt || !attempt->background) reportDownloadProgress({}, false);
        if (_reply->error() == QNetworkReply::NetworkError::NoError) drain(1);
        auto netErr = _reply->error();
        const QString netErrStr = _reply->errorString();
        const int httpStatus = _reply->attribute(QNetworkRequest::HttpStatusCodeAttribute).toInt();
        const QVariant contentLength = _reply->header(QNetworkRequest::ContentLengthHeader);
        _reply->deleteLater();

        const auto fail = [&tmp](const QString &error) {
            tmp.remove();
            return error;
        };
        if (interrupted) return fail(QStringLiteral("cancelled"));
        if (openFailed) {
            return fail(QObject::tr("Could not open file."));
        }
        if (writeFailed) {
            return fail(QObject::tr("Could not write file."));
        }
        if (tooLarge) {
            return fail(QObject::tr("Download failed: the file is larger than %1 bytes.").arg(maxBytes));
        }
        if (attempt) {
            HTTPResponse failure;
            failure.networkError = netErr;
            attempt->networkFailure = connectionFailed(failure);
            attempt->status = httpStatus;
        }
        // Our own aborts are reported above, so a cancel is the idle transfer timeout firing.
        if (netErr == QNetworkReply::NetworkError::OperationCanceledError) {
            return fail(QObject::tr("Download stalled: no data arrived for %1 seconds.").arg(kDownloadAssetIdleTimeoutMs / 1000));
        }
        if (netErr != QNetworkReply::NetworkError::NoError) {
            return fail(netErrStr);
        }

        if (httpStatus != 0 && (httpStatus < 200 || httpStatus >= 300)) {
            return fail(QObject::tr("Download failed: server returned HTTP status %1.").arg(httpStatus));
        }
        if (written == 0) {
            return fail(QObject::tr("Download failed: the server returned an empty response."));
        }
        // Qt strips it from a body it decompresses itself.
        if (contentLength.isValid() && contentLength.toLongLong() != written) {
            if (attempt) attempt->networkFailure = true;
            return fail(QObject::tr("Download failed: the file arrived incomplete."));
        }

        tmp.close();
        QFile::remove(filePath);
        if (!tmp.rename(filePath)) {
            tmp.remove();
            return QObject::tr("Could not save downloaded file.");
        }
        return "";
    }

} // namespace Configs_network
