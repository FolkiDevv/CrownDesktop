#pragma once

#include <QObject>
#include <QSsl>
#include <QUrl>
#include <functional>

class QNetworkProxy;

namespace Configs_network {
    struct HTTPResponse {
        QString error;
        QByteArray data;
        QList<QPair<QByteArray, QByteArray>> header;
        // HTTP status; 0 when no response arrived.
        int status = 0;
        // QNetworkReply::NetworkError of the request; 0 for none.
        int networkError = 0;
        // The body grew past HttpGetOptions::maxBytes.
        bool tooLarge = false;
        // A later hop can fail without a status even though the original server answered.
        bool redirected = false;
    };

    // The updater chooses a fresh route for each attempt. Only network
    // failures and HTTP status codes are eligible for its retry policy.
    struct AssetAttempt {
        const QNetworkProxy *proxy;
        // Called on the download worker before the request and from its event loop.
        // Avoid GUI access. Captures must stay valid until DownloadAsset returns.
        std::function<bool()> allowed;
        bool background = false;
        bool networkFailure = false;
        int status = 0;
        std::function<void(qint64, qint64)> progress = {};
    };

    bool UpdateDirectProxy(QNetworkProxy *proxy);

    struct DownloadProgressReport
    {
        QString fileName;
        qint64 downloadedSize;
        qint64 totalSize;
    };

    struct HttpGetOptions {
        bool useProxy = false;
        bool subscription = false;
        // > 0 aborts the transfer once the body exceeds it and reports an error.
        qint64 maxBytes = 0;
        // Empty sends the global User-Agent.
        QString userAgent;
        QList<QPair<QByteArray, QByteArray>> headers;
        QSsl::SslProtocol tlsProtocol = QSsl::SecureProtocols;
        bool http2 = true;
        // Verifies the certificate even when net_insecure is on.
        bool strictTls = false;
        // Extra headers for one hop of the request, its redirects included: asked with each hop's URL. When set, HttpGet
        // follows the redirects itself (never from https to http, at most 50).
        std::function<QList<QPair<QByteArray, QByteArray>>(const QUrl &hop)> hopHeaders;
    };

    // DefaultProxy disables fallback while no profile is running.
    void SetSubscriptionRoute(const QNetworkProxy &proxy);

    // net_use_proxy, useProxy and an armed kill switch require a running profile. System proxy mode only applies
    // while a profile is running. Without the mixed inbound a running Tun Mode captures the request instead.
    // False with *error set when nothing can proxy it.
    bool RequestUsesMixedInbound(bool useProxy, QString *error);

    // The proxy to set when RequestUsesMixedInbound says yes.
    QNetworkProxy MixedInboundProxy();

    class NetworkRequestHelper : QObject {
        Q_OBJECT

        static HTTPResponse getOnce(const QString &url, const HttpGetOptions &options, const QNetworkProxy &proxy);

        explicit NetworkRequestHelper(QObject *parent) : QObject(parent){};

        ~NetworkRequestHelper() override = default;
        ;

    public:
        static HTTPResponse HttpGet(const QString &url, bool useProxy = false);

        static HTTPResponse HttpGet(const QString &url, const HttpGetOptions &options);

        static QString GetHeader(const QList<QPair<QByteArray, QByteArray>> &header, const QString &name);

        // maxBytes > 0 stops a download that grows past it.
        static QString DownloadAsset(const QString &url, const QString &fileName, bool useProxy = false, bool strictTls = false,
                                     qint64 maxBytes = 0, AssetAttempt *attempt = nullptr);

        // Receives DownloadAsset progress on the main thread: show false ends the report. Without a sink nothing is reported.
        using DownloadProgressSink = std::function<void(const DownloadProgressReport &report, bool show)>;

        static void SetDownloadProgressSink(DownloadProgressSink sink);
    };
} // namespace Configs_network

using namespace Configs_network;
