#include "src/crown/ui/tray/TaskbarTheme.h"

#ifdef Q_OS_WIN
#include <QWinEventNotifier>

#include <windows.h>
#endif

namespace Crown::Ui {

#ifdef Q_OS_WIN
    namespace {

        // A missing value (Windows 10 before 1903) is the dark taskbar those versions have.
        bool taskbarThemeReadLight(HKEY key) {
            DWORD value = 0;
            DWORD size = sizeof(value);
            DWORD type = 0;
            if (RegQueryValueExW(key, L"SystemUsesLightTheme", nullptr, &type, reinterpret_cast<LPBYTE>(&value), &size) != ERROR_SUCCESS ||
                type != REG_DWORD) {
                return false;
            }
            return value != 0;
        }

    }

    TaskbarTheme::TaskbarTheme(QObject *parent) : QObject(parent) {
        HKEY key = nullptr;
        if (RegOpenKeyExW(HKEY_CURRENT_USER, L"Software\\Microsoft\\Windows\\CurrentVersion\\Themes\\Personalize", 0,
                          KEY_QUERY_VALUE | KEY_NOTIFY, &key) != ERROR_SUCCESS) {
            return;
        }
        m_key = key;
        m_light = taskbarThemeReadLight(key);
        HANDLE event = CreateEventW(nullptr, FALSE, FALSE, nullptr);
        if (event == nullptr) return;
        m_event = event;
        m_notifier = new QWinEventNotifier(event, this);
        connect(m_notifier, &QWinEventNotifier::activated, this, &TaskbarTheme::onKeyChanged);
        watch();
    }

    TaskbarTheme::~TaskbarTheme() {
        if (m_notifier != nullptr) m_notifier->setEnabled(false);
        // Closing the key ends its pending notification; the event goes after it.
        if (m_key != nullptr) RegCloseKey(static_cast<HKEY>(m_key));
        if (m_event != nullptr) CloseHandle(static_cast<HANDLE>(m_event));
    }

    void TaskbarTheme::watch() {
        // One notification per call: armed again after each change.
        if (RegNotifyChangeKeyValue(static_cast<HKEY>(m_key), FALSE, REG_NOTIFY_CHANGE_LAST_SET, static_cast<HANDLE>(m_event), TRUE) !=
            ERROR_SUCCESS) {
            m_notifier->setEnabled(false);
        }
    }

    void TaskbarTheme::onKeyChanged() {
        watch();
        const bool light = taskbarThemeReadLight(static_cast<HKEY>(m_key));
        if (light == m_light) return;
        m_light = light;
        emit changed();
    }
#else
    TaskbarTheme::TaskbarTheme(QObject *parent) : QObject(parent) {}

    TaskbarTheme::~TaskbarTheme() = default;
#endif

}
