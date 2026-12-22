#include "Audio.h"

#include <QFile>
#include <QThread>
#include <array>
#include <memory>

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
        struct Samples {
            std::array<QByteArray, 5> effects, tones;
            Samples() {
                static const char *names[]{"jump", "gem", "shieldPickup", "shieldBreak", "hit"};
                for (int i = 0; i < int(effects.size()); ++i) {
                    QFile file(QStringLiteral(":/runner/") + names[i] + ".pcm");
                    if (file.open(QIODevice::ReadOnly)) effects[i] = pitchSample(file.readAll(), 1.);
                }
                static const double pitches[]{1, 1.125, 1.25, 1.5, 1.667};
                for (int i = 0; i < int(tones.size()); ++i) tones[i] = pitchSample(effects[int(Sound::Gem)], pitches[i]);
            }
        };

        // The distributed static Qt has no Multimedia module. Play a short mono PCM voice
        // on a worker, without spawning helpers, writing files or changing system volume.
        void playSample(QByteArray &pcm) {
#if defined(Q_OS_WIN)
            WAVEFORMATEX format{WAVE_FORMAT_PCM, 1, 48000, 96000, 2, 16, 0};
            struct Output {
                HWAVEOUT device{};
                HANDLE done = CreateEventW(nullptr, FALSE, FALSE, nullptr);
                ~Output() {
                    if (device) waveOutClose(device);
                    if (done) CloseHandle(done);
                }
            };
            // Per sound, never thread_local: that destructor runs under the loader lock when the pool's thread expires.
            // waveOutClose never returns there, and from then on no new thread of the process can start.
            Output output;
            auto &[device, done] = output;
            if (!done) return;
            if (waveOutOpen(&device, WAVE_MAPPER, &format, reinterpret_cast<DWORD_PTR>(done), 0, CALLBACK_EVENT) !=
                MMSYSERR_NOERROR) {
                device = nullptr;
                return;
            }
            WAVEHDR buffer{};
            buffer.lpData = pcm.data();
            buffer.dwBufferLength = DWORD(pcm.size());
            if (waveOutPrepareHeader(device, &buffer, sizeof(buffer)) == MMSYSERR_NOERROR) {
                ResetEvent(done);
                const bool written = waveOutWrite(device, &buffer, sizeof(buffer)) == MMSYSERR_NOERROR;
                const bool played = written && WaitForSingleObject(done, DWORD(pcm.size() / 96 + 300)) == WAIT_OBJECT_0;
                if (!played || !(buffer.dwFlags & WHDR_DONE)) waveOutReset(device);
                waveOutUnprepareHeader(device, &buffer, sizeof(buffer));
            }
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
            struct BufferAttr {
                quint32 maxlength, tlength, prebuf, minreq, fragsize;
            };
            using Open = void *(*)(const char *, const char *, int, const char *, const char *, const SampleSpec *,
                                   const void *, const BufferAttr *, int *);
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
            constexpr auto automatic = quint32(-1);
            const BufferAttr buffer{automatic, 40 * 96, automatic, automatic, automatic}; // Target 40 ms at 48 kHz.
            thread_local std::unique_ptr<void, Free> stream(nullptr, closeStream);
            if (!stream) stream.reset(openStream(nullptr, "Crown", 1, nullptr, "Runner", &spec, nullptr, &buffer, nullptr));
            if (stream && (writeStream(stream.get(), pcm.constData(), pcm.size(), nullptr) < 0 ||
                           drain(stream.get(), nullptr) < 0))
                stream.reset();
#else
            Q_UNUSED(pcm)
#endif
        }
    }

    void Audio::play(Sound sound, int volume) {
        if (sound == Sound::Hit) note = 0;
        if (volume <= 0) return;
        static const int melody[]{0, 1, 2, 3, 4, 3, 2, 1};
        const bool played = voices.start(sound, [sound, tone = melody[note], volume] {
            static const Samples samples;
            QByteArray pcm = sound == Sound::Gem ? samples.tones[tone] : samples.effects[int(sound)];
            if (pcm.isEmpty()) return;
            if (volume < 100) {
                char *data = pcm.data();
                for (qsizetype i = 0; i < pcm.size(); i += 2) {
                    const auto v = qFromLittleEndian<qint16>(data + i);
                    qToLittleEndian<qint16>(qint16(v * volume / 100), data + i);
                }
            }
            playSample(pcm);
        });
        if (played && sound == Sound::Gem) note = (note + 1) % std::size(melody);
    }
}
