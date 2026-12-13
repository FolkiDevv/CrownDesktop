#pragma once

#include <QObject>

class QWinEventNotifier;

namespace Crown::Ui {

    // The theme of the Windows taskbar (#169), which Windows keeps apart from the apps' theme: «SystemUsesLightTheme» under
    // HKCU\Software\Microsoft\Windows\CurrentVersion\Themes\Personalize. Followed live through a registry change
    // notification. Linux and macOS do not tell their panel's theme: light() is false there and changed() never comes.
    class TaskbarTheme : public QObject {
        Q_OBJECT

    public:
        explicit TaskbarTheme(QObject *parent = nullptr);
        ~TaskbarTheme() override;

        bool light() const { return m_light; }

    signals:
        void changed();

    private:
#ifdef Q_OS_WIN
        void watch();
        void onKeyChanged();

        void *m_key = nullptr;  // HKEY
        void *m_event = nullptr;  // HANDLE
        QWinEventNotifier *m_notifier = nullptr;
#endif
        bool m_light = false;
    };

}
