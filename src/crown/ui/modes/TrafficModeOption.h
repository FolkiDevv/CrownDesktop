#pragma once

#include "src/crown/modes/TrafficModes.h"
#include "src/crown/ui/widgets/Pressable.h"

namespace Crown::Ui {

    // One mode in the list «Режим трафика» of «Маршрутизация» (#164): a radio, the title and the description (the
    // mockup's .mrow in a .mlist).
    class TrafficModeOption : public Pressable {
        Q_OBJECT

    public:
        TrafficModeOption(const TrafficModes::Option &option, bool checked, QWidget *parent = nullptr);

        TrafficModes::Mode mode() const { return m_mode; }
        void setChecked(bool checked);
        // Set by the list: its outer corners are rounded.
        void setRoundedCorners(bool top, bool bottom);

    protected:
        void paintEvent(QPaintEvent *event) override;

    private:
        TrafficModes::Mode m_mode;
        bool m_checked;
        bool m_roundTop = true;
        bool m_roundBottom = true;
    };

}
