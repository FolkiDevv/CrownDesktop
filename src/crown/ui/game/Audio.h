#pragma once

#include "Course.h"
#include <QThreadPool>
#include <QtEndian>

namespace Crown::Ui::Runner {
    // The melody only raises pitch. Samples are mono signed 16-bit little-endian.
    inline QByteArray pitchSample(const QByteArray &raw, double pitch) {
        if (raw.isEmpty() || raw.size() % 2 || !(pitch >= 1.)) return {};
        if (pitch == 1.) return raw;
        const auto count = qsizetype(raw.size() / 2 / pitch);
        if (!count) return {};
        QByteArray pcm(count * 2, Qt::Uninitialized);
        for (qsizetype i = 0; i < count; ++i) {
            const auto v = qFromLittleEndian<qint16>(raw.constData() + 2 * qsizetype(i * pitch));
            qToLittleEndian<qint16>(v, pcm.data() + 2 * i);
        }
        return pcm;
    }

    class Voices {
    public:
        Voices() {
            gems.setMaxThreadCount(5);
            effects.setMaxThreadCount(3);
            for (auto *pool : {&gems, &effects}) pool->setExpiryTimeout(2000);
        }

        template <class Play> bool start(Sound sound, Play play) {
            // A late note would be out of sync. Never queue it or borrow a jump, shield or hit slot.
            return (sound == Sound::Gem ? gems : effects).tryStart(std::move(play));
        }

    private:
        QThreadPool gems, effects;
    };

    class Audio {
    public:
        void play(Sound sound, int volume);

    private:
        Voices voices;
        int note = 0;
    };
}
