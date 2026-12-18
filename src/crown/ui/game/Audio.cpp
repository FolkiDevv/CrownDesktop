#include "Audio.h"

#include <QFile>
#include <QThread>
#include <QtEndian>

#if defined(Q_OS_WIN)
#include <qt_windows.h>
#include <mmsystem.h>
#elif defined(Q_OS_MACOS)
#include <AudioToolbox/AudioToolbox.h>
#elif defined(Q_OS_LINUX)
#include <QLibrary>
#endif

namespace Crown::Ui::Runner {
    namespace {
        // The distributed static Qt has no Multimedia module. Play a short mono PCM voice
        // on a worker, without spawning helpers, writing files or changing system volume.
        void playSample(QByteArray &pcm) {
#if defined(Q_OS_WIN)
            WAVEFORMATEX format{WAVE_FORMAT_PCM, 1, 48000, 96000, 2, 16, 0};
            HWAVEOUT device{};
            HANDLE done = CreateEventW(nullptr, FALSE, FALSE, nullptr);
            if (!done) return;
            if (waveOutOpen(&device, WAVE_MAPPER, &format, reinterpret_cast<DWORD_PTR>(done), 0, CALLBACK_EVENT) ==
                MMSYSERR_NOERROR) {
                WAVEHDR buffer{};
                buffer.lpData = pcm.data();
                buffer.dwBufferLength = DWORD(pcm.size());
                if (waveOutPrepareHeader(device, &buffer, sizeof(buffer)) == MMSYSERR_NOERROR) {
                    ResetEvent(done);
                    if (waveOutWrite(device, &buffer, sizeof(buffer)) == MMSYSERR_NOERROR) {
                        WaitForSingleObject(done, 1200);
                        waveOutReset(device);
                    }
                    waveOutUnprepareHeader(device, &buffer, sizeof(buffer));
                }
                waveOutClose(device);
            }
            CloseHandle(done);
#elif defined(Q_OS_MACOS)
            AudioStreamBasicDescription format{48000,
                                               kAudioFormatLinearPCM,
                                               kLinearPCMFormatFlagIsSignedInteger | kLinearPCMFormatFlagIsPacked,
                                               2,
                                               1,
                                               2,
                                               1,
                                               16,
                                               0};
            AudioQueueRef queue = nullptr;
            auto complete = [](void *, AudioQueueRef, AudioQueueBufferRef) {};
            if (AudioQueueNewOutput(&format, complete, nullptr, nullptr, nullptr, 0, &queue) != noErr) return;
            AudioQueueBufferRef buffer = nullptr;
            if (AudioQueueAllocateBuffer(queue, UInt32(pcm.size()), &buffer) == noErr) {
                memcpy(buffer->mAudioData, pcm.constData(), pcm.size());
                buffer->mAudioDataByteSize = UInt32(pcm.size());
                if (AudioQueueEnqueueBuffer(queue, buffer, 0, nullptr) == noErr && AudioQueueStart(queue, nullptr) == noErr)
                    QThread::msleep(pcm.size() / 96 + 60);
            }
            AudioQueueDispose(queue, true);
#elif defined(Q_OS_LINUX)
            // libpulse-simple is also implemented by PipeWire. It is optional at runtime.
            struct SampleSpec {
                int format;
                quint32 rate;
                quint8 channels;
            };
            using Open = void *(*)(const char *, const char *, int, const char *, const char *, const SampleSpec *,
                                   const void *, const void *, int *);
            using Write = int (*)(void *, const void *, size_t, int *);
            using Drain = int (*)(void *, int *);
            using Free = void (*)(void *);
            static const auto openStream = reinterpret_cast<Open>(QLibrary::resolve("libpulse-simple.so.0", "pa_simple_new"));
            static const auto writeStream =
                reinterpret_cast<Write>(QLibrary::resolve("libpulse-simple.so.0", "pa_simple_write"));
            static const auto drain = reinterpret_cast<Drain>(QLibrary::resolve("libpulse-simple.so.0", "pa_simple_drain"));
            static const auto closeStream =
                reinterpret_cast<Free>(QLibrary::resolve("libpulse-simple.so.0", "pa_simple_free"));
            if (!openStream || !writeStream || !drain || !closeStream) return;
            const SampleSpec spec{3, 48000, 1}; // PA_SAMPLE_S16LE, PA_STREAM_PLAYBACK
            if (auto stream = openStream(nullptr, "Crown", 1, nullptr, "Runner", &spec, nullptr, nullptr, nullptr)) {
                if (writeStream(stream, pcm.constData(), pcm.size(), nullptr) == 0) drain(stream, nullptr);
                closeStream(stream);
            }
#else
            Q_UNUSED(pcm)
#endif
        }
    }

    Audio::Audio() {
        voices.setMaxThreadCount(8);
        voices.setExpiryTimeout(2000);
    }

    void Audio::play(Sound sound, int volume) {
        if (sound == Sound::Hit) note = 0;
        if (volume <= 0) return;
        static const double melody[]{1, 1.125, 1.25, 1.5, 1.667, 1.5, 1.25, 1.125};
        const double pitch = sound == Sound::Gem ? melody[note++ % 8] : 1.;
        voices.tryStart([sound, pitch, volume] {
            static const char *names[]{"jump", "gem", "shieldPickup", "shieldBreak", "hit"};
            QFile file(QStringLiteral(":/runner/") + names[int(sound)] + ".pcm");
            if (!file.open(QIODevice::ReadOnly)) return;
            const QByteArray original = file.readAll();
            QByteArray pcm(int(original.size() / 2 / pitch) * 2, Qt::Uninitialized);
            for (int i = 0; i < pcm.size() / 2; ++i) {
                const auto v = qFromLittleEndian<qint16>(original.constData() + 2 * int(i * pitch));
                qToLittleEndian<qint16>(qint16(v * volume / 100), pcm.data() + 2 * i);
            }
            playSample(pcm);
        });
    }
}
