#pragma once

#include <QClipboard>
#include <QGuiApplication>
#include <QMimeData>

namespace SensitiveClipboard {
    // The next paste still needs the original text. Ask Windows not to retain or sync a copy.
    inline void Copy(const QString &text) {
#ifdef Q_OS_WIN
        auto *mime = new QMimeData;
        mime->setText(text);
        const QByteArray no(4, '\0');
        mime->setData(QStringLiteral("application/x-qt-windows-mime;value=\"CanIncludeInClipboardHistory\""), no);
        mime->setData(QStringLiteral("application/x-qt-windows-mime;value=\"CanUploadToCloudClipboard\""), no);
        QGuiApplication::clipboard()->setMimeData(mime);
#else
        QGuiApplication::clipboard()->setText(text);
#endif
    }
}
