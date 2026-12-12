// FolkiDevv/CrownDesktop#144: a core that Throne killed itself (exit, restart) is no crash of the core, and a core
// that died by itself is one, even while a kill of Throne was on its way. Runs real child processes (this binary
// again) through QProcess, so it checks what Qt reports for each exit, not only the rule. Build with -DCROWN_TESTS=ON:
// `cmake --build build --target crown_core_exit_test`, then run it; it prints each check and exits 1 when one fails.

#include <cstdio>
#include <cstdlib>

#include <QCoreApplication>
#include <QProcess>
#include <QThread>

#include "include/sys/Process.hpp"

namespace {
    int failures = 0;

    void check(bool ok, const char *what) {
        std::printf("%s  %s\n", ok ? "ok  " : "FAIL", what);
        if (!ok) ++failures;
    }

    struct Exit {
        bool finished = false;
        QProcess::ExitStatus status = QProcess::NormalExit;
        int code = 0;
        // What errorOccurred(Crashed) saw, if it came: CoreSupervisor reads the exit there too.
        bool crashedSignal = false;
        QProcess::ExitStatus crashedStatus = QProcess::NormalExit;
        int crashedCode = 0;
    };

    // Starts this binary as a child with mode; kills it once it runs when kill is set.
    Exit runChild(const char *mode, bool kill) {
        QProcess child;
        Exit exit;
        QObject::connect(&child, &QProcess::errorOccurred, &child, [&child, &exit](QProcess::ProcessError error) {
            if (error != QProcess::Crashed) return;
            exit.crashedSignal = true;
            exit.crashedStatus = child.exitStatus();
            exit.crashedCode = child.exitCode();
        });
        child.start(QCoreApplication::applicationFilePath(), {QString::fromLatin1(mode)});
        if (!child.waitForStarted(10000)) return exit;
        if (kill) child.kill();
        exit.finished = child.waitForFinished(20000);
        exit.status = child.exitStatus();
        exit.code = child.exitCode();
        std::printf("      %s%s: status=%s code=%d\n", mode, kill ? " + kill()" : "",
                    exit.status == QProcess::CrashExit ? "crash" : "normal", exit.code);
        return exit;
    }

    void ownKill() {
        const Exit exit = runChild("--child-sleep", true);
        check(exit.finished, "a killed child finishes");
        check(Configs_sys::IsOwnKill(true, exit.status, exit.code), "Throne's own kill() is an own kill (no crash)");
        check(!Configs_sys::IsOwnKill(false, exit.status, exit.code), "the same exit without Throne's kill is no own kill");
        check(exit.crashedSignal && Configs_sys::IsOwnKill(true, exit.crashedStatus, exit.crashedCode),
              "errorOccurred(Crashed) already sees the own kill's status and code");
    }

    void exitedByItself() {
        const Exit exit = runChild("--child-exit", false);
        check(exit.finished && exit.status == QProcess::NormalExit && exit.code == 3, "a child exits with its own code 3");
        check(!Configs_sys::IsOwnKill(true, exit.status, exit.code), "an own exit during a kill request stays a failure");
    }

    void abortedByItself() {
        // As a Go core with GOTRACEBACK=crash ends after a panic.
        const Exit exit = runChild("--child-abort", false);
        check(exit.finished, "an aborting child finishes");
        check(!Configs_sys::IsOwnKill(true, exit.status, exit.code), "an abort during a kill request stays a crash");
    }

    void cleanExit() {
        const Exit exit = runChild("--child-clean", false);
        check(exit.finished && exit.status == QProcess::NormalExit && exit.code == 0, "a child exits cleanly");
        check(!Configs_sys::IsOwnKill(true, exit.status, exit.code), "a clean exit is no kill");
    }
} // namespace

int main(int argc, char *argv[]) {
    if (argc > 1) {
        const QByteArray mode = argv[1];
        if (mode == "--child-sleep") {
            QThread::sleep(60);
            return 0;
        }
        if (mode == "--child-exit") return 3;
        if (mode == "--child-clean") return 0;
        if (mode == "--child-abort") {
#ifdef _WIN32
            // No abort dialog and no WER report for the test's own child.
            _set_abort_behavior(0, _WRITE_ABORT_MSG | _CALL_REPORTFAULT);
#endif
            std::abort();
        }
    }
    QCoreApplication app(argc, argv);
    ownKill();
    exitedByItself();
    abortedByItself();
    cleanExit();
    std::printf("%s\n", failures == 0 ? "all checks passed" : "some checks failed");
    return failures == 0 ? 0 : 1;
}
