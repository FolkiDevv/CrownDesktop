#pragma once

#include "src/crown/ui/widgets/Pressable.h"

class QLabel;

namespace Crown::Ui {

    class LineIcon;

    // «Что-то не работает?» on top of «Настройки» (the mockup's .repair): a primary button with the wrench, a subtitle and
    // a chevron. Opens «Починка» in the simple window.
    class RepairEntry : public Pressable {
        Q_OBJECT

    public:
        explicit RepairEntry(QWidget *parent = nullptr);

    protected:
        void paintEvent(QPaintEvent *event) override;

    private:
        void applyColors();

        LineIcon *m_wrench;
        LineIcon *m_chevron;
        QLabel *m_title;
        QLabel *m_subtitle;
    };

}
