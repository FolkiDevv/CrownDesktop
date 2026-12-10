#pragma once

#include <QString>

class QWidget;

namespace Crown::Ui {

    class SettingsRow;

    // What the user sees of Crown::Update::Updater (FolkiDevv/CrownDesktop#9), in both interfaces.
    //
    // - «Check for updates» in the simple settings and in the classic interface's menu check at once and answer: up to
    //   date, an error, or the offer.
    // - The background check offers a new version once: at once when the simple window is on screen, otherwise the next
    //   time it is shown. «Later» keeps quiet about that version; the settings row still shows it.
    // - The offer shows the release's changes and installs it (Windows) or saves the verified archive (Linux, macOS).
    //   Its outcome, a failure or the saved archive, shows in the active interface.
    namespace UpdateUi {

        // Crown::Ui::Install: starts the updater and its prompts.
        void Install();

        // The simple settings' row: its subtitle follows the updater, a click checks and answers.
        void BindRow(SettingsRow *row);

        // The classic interface's «Check for updates» (MainWindow::CheckUpdate), with its dialogs.
        void CheckFromClassic(QWidget *parent);

    }

}
