#pragma once

#include <functional>

#include <QString>

class QWidget;

// The connection method of the simple interface (ADR 0005, ADR 0007): TUN through the TUN service by default, the system
// proxy, or «Только прокси» (#165): neither, so Crown changes nothing in the system and only programs pointed at the core's
// mixed inbound (Throne's inbound_address and inbound_socks_port, HTTP and SOCKS5) go through the VPN. Crown keeps the
// user's choice in CrownSettings and applies it to Throne through ConnectionManager::setTun and setSystemProxy. Without the right to run the core elevated, a TUN connection first asks, inside the window, for the
// administrator's permission once; the simple interface never offers to restart all of Crown as administrator.
namespace Crown::Ui::ConnectionMethod {

    enum class Method { Tun, SystemProxy, ProxyOnly };

    // CrownSettings key: "tun", "proxy" or "proxy_only". A profile that never chose gets "tun".
    extern const QString Key;

    // The value of Key for a method, and back; an unknown value is TUN.
    QString KeyOf(Method method);
    Method FromKey(const QString &value);

    Method Current();
    // Actual system mode, falling back to the choice while TUN permission is pending.
    Method Effective();

    // Once, when the settings page is built: applies the choice to Throne and follows the core's restarts.
    void Install();

    // «Способ подключения» in the settings. Switching to TUN while connected without the right asks for it at once; the
    // running connection keeps the system proxy until TUN is applied.
    void Choose(Method method, QWidget *inWindow);

    // The TUN service: the core runs elevated without a prompt at connect. On Windows that is Sys::CoreElevation's
    // scheduled task, which the installer (#7) or one in-window grant registers. Everything that asks "is the service
    // there?" asks here, so another mechanism changes only this function.
    bool ServiceAvailable();

    // «Установить службу» of «Починка» (#88): the same in-window permission dialog as a TUN connection without the
    // right; «Разрешить» registers the service and chooses TUN.
    void InstallService(QWidget *inWindow);

    // Before the simple interface (the connect button, the tray) starts a profile: runs connect now, or after the user
    // answered the permission dialog; never when they dismissed it. A start that skipped this (Throne's tray or hotkey,
    // the autoconnect at launch) while TUN cannot run is stopped and asks the same question.
    void BeforeConnect(QWidget *inWindow, const std::function<void()> &connect);

    // Hook, MainWindow::requestCorePrivileges for an unconfirmed request: true when the simple interface is active and took
    // the question, so Throne's dialogs stay hidden.
    bool AskCorePrivileges();

}
