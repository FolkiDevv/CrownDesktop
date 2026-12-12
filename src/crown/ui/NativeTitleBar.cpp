// Kept out of the MSVC unity build (src/crown/crown.cmake): <windows.h> macros must not reach the next file of a batch.
#include "src/crown/ui/NativeTitleBar.h"

#include <QWidget>

#ifdef Q_OS_WIN
#include <windows.h>
#include <dwmapi.h>
#endif

namespace Crown::Ui {

    void ApplyDarkTitleBar(QWidget *window, bool dark) {
#ifdef Q_OS_WIN
        if (!window->testAttribute(Qt::WA_WState_Created)) return;
        const BOOL value = dark ? TRUE : FALSE;
        constexpr DWORD immersiveDarkMode = 20;  // DWMWA_USE_IMMERSIVE_DARK_MODE, Windows 10 20H1 and later.
        DwmSetWindowAttribute(reinterpret_cast<HWND>(window->winId()), immersiveDarkMode, &value, sizeof(value));
#else
        Q_UNUSED(window)
        Q_UNUSED(dark)
#endif
    }

}
