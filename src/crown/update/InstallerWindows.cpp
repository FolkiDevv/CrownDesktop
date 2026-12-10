// Kept out of the MSVC unity build (src/crown/crown.cmake): <windows.h> macros must not reach the next file of a batch.
#include "src/crown/update/Installer.h"

#include <QCoreApplication>
#include <QDir>
#include <QFileInfo>
#include <QMetaObject>
#include <QObject>
#include <QPointer>

#include <string>
#include <thread>

#include <windows.h>
#include <shellapi.h>

namespace Crown::Update::Installer {

    namespace {

        // Inno Setup's exit codes (https://jrsoftware.org/ishelp/topic_setupexitcodes.htm).
        QString crownInstallerExitText(DWORD code) {
            switch (code) {
            case 1:
                return QCoreApplication::translate("Crown::Update::Updater", "The installer could not start");
            case 2:
            case 5:
                return QCoreApplication::translate("Crown::Update::Updater", "The installation was cancelled");
            default:
                return QCoreApplication::translate("Crown::Update::Updater", "The installer stopped with code %1").arg(code);
            }
        }

    }

    QString Start(const QString &path, QObject *context, const std::function<void(const QString &error)> &finished) {
        // Silent, as an update; Crown is closed and started again by the installer itself, in the tray as it ran.
        const std::wstring file = QDir::toNativeSeparators(path).toStdWString();
        std::wstring commandLine = L"\"" + file + L"\" /VERYSILENT /SUPPRESSMSGBOXES /NORESTART";
        const std::wstring directory = QDir::toNativeSeparators(QFileInfo(path).absolutePath()).toStdWString();

        // Without elevation: the installer asks for it itself, and so knows the user to start Crown as afterwards. Started
        // elevated, it would not start Crown again (windows_installer.iss CanStartAsUser).
        STARTUPINFOW startup{};
        startup.cb = sizeof(startup);
        PROCESS_INFORMATION process{};
        HANDLE handle = nullptr;
        if (CreateProcessW(file.c_str(), commandLine.data(), nullptr, nullptr, FALSE, 0, nullptr, directory.c_str(), &startup,
                           &process)) {
            CloseHandle(process.hThread);
            handle = process.hProcess;
        } else if (const DWORD error = GetLastError(); error == ERROR_ELEVATION_REQUIRED) {
            // An installer that demands elevation in its manifest: the shell asks for it.
            SHELLEXECUTEINFOW execute{};
            execute.cbSize = sizeof(execute);
            execute.fMask = SEE_MASK_NOCLOSEPROCESS | SEE_MASK_NOASYNC;
            execute.lpVerb = L"open";
            execute.lpFile = file.c_str();
            execute.lpParameters = L"/VERYSILENT /SUPPRESSMSGBOXES /NORESTART";
            execute.lpDirectory = directory.c_str();
            execute.nShow = SW_SHOWNORMAL;
            if (!ShellExecuteExW(&execute) || execute.hProcess == nullptr) {
                const DWORD shellError = GetLastError();
                return shellError == ERROR_CANCELLED
                    ? QCoreApplication::translate("Crown::Update::Updater", "The installation was cancelled")
                    : QCoreApplication::translate("Crown::Update::Updater", "Could not start the installer (error %1)").arg(shellError);
            }
            handle = execute.hProcess;
        } else {
            return QCoreApplication::translate("Crown::Update::Updater", "Could not start the installer (error %1)").arg(error);
        }

        // A successful installation closes this Crown before the installer exits; an installer that exits while Crown
        // still runs did not install.
        QPointer<QObject> target(context);
        std::thread([handle, target, finished] {
            WaitForSingleObject(handle, INFINITE);
            DWORD code = 0;
            if (!GetExitCodeProcess(handle, &code)) code = 1;
            CloseHandle(handle);
            if (target == nullptr) return;
            // 0: installed, yet this Crown was not closed: it is not the copy the installer replaced.
            const QString error = code == 0 ? QString() : crownInstallerExitText(code);
            QMetaObject::invokeMethod(target.data(), [finished, error] { finished(error); }, Qt::QueuedConnection);
        }).detach();
        return {};
    }

}
