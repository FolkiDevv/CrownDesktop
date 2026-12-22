// The game's voices expire after two quiet seconds. A sound device closed while such a thread exits (on Windows, under the
// loader lock) left the process unable to start any thread: server checks never ran and the window froze.
#include "../Audio.h"

#include <QCoreApplication>
#include <QSemaphore>
#include <QThread>
#include <cstdio>
#include <memory>
#if defined(Q_OS_WIN)
#include <qt_windows.h>
#include <mmsystem.h>
#endif

using namespace Crown::Ui::Runner;

int main(int argc, char **argv) {
    QCoreApplication app(argc, argv);
#if defined(Q_OS_WIN)
    if (waveOutGetNumDevs() == 0) {
        std::puts("SKIP: no sound device");
        return 77;
    }
#endif
    Audio audio;
    for (int i = 0; i < 3; ++i) {
        audio.play(Sound::Gem, 1);
        audio.play(Sound::Jump, 1);
        QThread::msleep(60);
    }
    // The longest sample, then the pools' expiry.
    QThread::msleep(800 + 2000 + 700);

    const auto ran = std::make_shared<QSemaphore>();
    auto *thread = QThread::create([ran] { ran->release(); });
    thread->start();
    if (!ran->tryAcquire(1, 5000)) {
        std::puts("FAIL: a new thread did not start after the voices expired");
        std::fflush(stdout);
#if defined(Q_OS_WIN)
        // An ordinary exit needs the lock that is stuck.
        TerminateProcess(GetCurrentProcess(), 1);
#endif
        return 1;
    }
    thread->wait();
    delete thread;
    std::puts("PASS");
    return 0;
}
