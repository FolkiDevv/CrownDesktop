#pragma once

#include <functional>

#include <QString>

class MainWindow;
class QMenu;
class QWidget;

// The simple and the classic interface in one app (ADR 0004, FolkiDevv/Crown#38): every start opens the simple one;
// the classic one opens only from the advanced mode, after a warning, and the choice is not remembered. MainWindow is
// still created at every start (EnginePolicy, exit and hotkeys live on it) but stays hidden while the simple
// interface is active.
namespace Crown::Ui {

    class CrownTray;
    class SimpleWindow;

    // ---- Hooks: each is a single call or condition in Throne's code (listed in src/crown/README.md). ----

    // main.cpp, right after UI_InitMainWindow(): creates the simple window and shows it unless Throne starts in the
    // tray (start_minimal, -tray).
    void Install(MainWindow *classic);

    // MainWindow::trayClickEvent: true when the simple interface took the click (it is the active one). Throne's tray
    // icon is hidden then, so only the "show-main-window" hotkey still comes this way.
    bool HandleTrayClick();

    // MainWindow::applySettingsUi, in place of showing Throne's tray icon: shows the active interface's tray icon,
    // Crown's or Throne's, and hides the other one; none while disable_tray is set.
    void ApplyTrays();

    // In place of ActivateWindow(MainWindow) where the user asks for "the window": a second launch, the tray menu's
    // «Show window», the macOS dock icon. Brings up the active interface.
    void ShowActive(QWidget *classic);

    // MainWindow::request_unattended_exit: whether the active interface is hidden, so a restart stays in the tray.
    bool ActiveHidden(const QWidget *classic);

    // The program menu of the classic interface: adds «Новый интерфейс» on top.
    void AddReturnAction(QMenu *programMenu);

    // GuiStartup, next to Throne's translator: res/translations/crown_<locale>.ts; an empty locale is English.
    void LoadTranslator(const QString &locale);

    // ---- For the simple interface. ----

    SimpleWindow *Window();
    // The simple interface is the active one (the classic one was not opened from the advanced mode).
    bool SimpleActive();
    // Hides the simple window and shows the classic interface; until the next start or «Новый интерфейс».
    void OpenClassic();
    // Hides the classic interface and shows the simple window.
    void OpenSimple();
    // The tray's «Выход»: ExitController::requestExit, queued; stops the core and quits.
    void QuitApp();
    // Whether the active interface's tray icon is shown: without it a hidden window has no way back, so closing quits.
    bool TrayVisible();
    // Crown's tray icon (#42); nullptr before Install().
    CrownTray *Tray();
    // An OS notification from the tray icon the active interface shows (Crown's, or the classic one while the classic
    // interface is active); a click runs onClick. Nothing when the tray is off, and on macOS (no notifications there yet).
    void ShowNotification(const QString &title, const QString &text, const std::function<void()> &onClick = {});

}
