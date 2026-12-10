#pragma once

#include <functional>

#include <QString>

class QObject;

// How a verified installer becomes the installed Crown on Windows (Updater). It runs the installer
// silently: it closes this Crown, installs and starts Crown again (script/windows_installer.iss).
namespace Crown::Update::Installer {

    // Starts installing the file at path, already checked against its SHA-256. An error when nothing was started.
    // Otherwise finished runs on context's thread if the installation ends while this Crown still runs: with why it
    // failed (an error, a declined administrator prompt), or with an empty error when it installed a copy of Crown other
    // than this one. A successful update closes this Crown and starts the new one.
    QString Start(const QString &path, QObject *context, const std::function<void(const QString &error)> &finished);

}
