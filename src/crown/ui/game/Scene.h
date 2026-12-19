#pragma once

#include "Course.h"
#include <QImage>

class QPainter;

namespace Crown::Ui::Runner {
    inline constexpr char LightSky[] = "#a2b9dc";

    enum class Face { Smile, Blink, Wink, Sleep, Surprise, Dizzy };

    QImage landmark(int id);
    void actor(QPainter &p, Face face, bool ski, double time, int step = 0, double bank = 0, double edge = 1,
               bool lightBackdrop = false);
    void sparkle(QPainter &p, double x, double y, QColor color, int r = 1);

    struct IdleBackdrop {
        QImage image;
        bool dark = false;
    };

    struct Scene {
        bool winter, dark, reduced, asleep, hover, intro;
        double idleTime, greeting;
        const Course *course;
        static QRegion idleDamage(QRect field, bool winter, double previous, double now);
        void draw(QPainter &p, QSize size, IdleBackdrop &backdrop) const;

    private:
        void castle(QPainter &p, int width) const;
        void village(QPainter &p, int width) const;
        void idleDetails(QPainter &p, int width) const;
        void mascot(QPainter &p, int width) const;
        void snow(QPainter &p, int width, double h) const;
        void mountains(QPainter &p, int width, double h) const;
    };
}
