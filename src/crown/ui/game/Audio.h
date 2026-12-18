#pragma once

#include "Course.h"
#include <QThreadPool>

namespace Crown::Ui::Runner {
    class Audio {
    public:
        Audio();
        void play(Sound sound, int volume);

    private:
        QThreadPool voices;
        int note = 0;
    };
}
