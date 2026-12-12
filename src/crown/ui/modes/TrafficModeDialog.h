#pragma once

#include "src/crown/modes/TrafficModes.h"
#include "src/crown/ui/widgets/Pressable.h"
#include "src/crown/ui/widgets/SettingsRow.h"

namespace Crown::Ui {

    // «Режим трафика» inside the window (the mockup's dialog `modes`): the modes with their descriptions as radio rows.
    // Choosing one applies it (TrafficModes::select) and closes the dialog; a failure shows in a snackbar. The home card
    // and the settings row open it.
    namespace TrafficModeDialog {
        void Open(QWidget *inWindow);
    }

    // One mode in the dialog: a radio, the title and the description (the mockup's .mrow).
    class TrafficModeOption : public Pressable {
        Q_OBJECT

    public:
        TrafficModeOption(const TrafficModes::Option &option, bool checked, QWidget *parent = nullptr);

        TrafficModes::Mode mode() const { return m_mode; }
        // Set by the dialog: the list's outer corners are rounded.
        void setRoundedCorners(bool top, bool bottom);

    protected:
        void paintEvent(QPaintEvent *event) override;

    private:
        TrafficModes::Mode m_mode;
        bool m_checked;
        bool m_roundTop = true;
        bool m_roundBottom = true;
    };

    // «Настройки › Подключение › Режим трафика»: the current mode as the value, its description under the title.
    class TrafficModeRow : public SettingsRow {
        Q_OBJECT

    public:
        explicit TrafficModeRow(QWidget *parent = nullptr);

    protected:
        // Back from the classic interface, whose routing menu reports nothing.
        void showEvent(QShowEvent *event) override;

    private:
        void refresh();
    };

}
