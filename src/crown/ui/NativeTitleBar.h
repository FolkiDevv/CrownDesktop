#pragma once

class QWidget;

namespace Crown::Ui {

    // The system title bar follows the simple interface's theme rather than the system's (Windows; a no-op elsewhere).
    // Qt resets it on a system scheme change, so callers set it again then.
    void ApplyDarkTitleBar(QWidget *window, bool dark);

}
