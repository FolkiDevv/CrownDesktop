// The POSIX crash record handler of FolkiDevv/CrownDesktop#102 in a real crash: a child arms it and crashes by a
// signal, the parent checks the record and that the child still died of that signal (its default action, so the
// OS's core dump is not lost). No Qt: `g++ -std=c++17 -I. src/crown/telemetry/tests/CrashRecordPosixTest.cpp
// src/crown/telemetry/CrashRecord.cpp -ldl -o crash_test` from the repository's root, or -DCROWN_TESTS=ON.

#include <cstdio>
#include <cstdlib>
#include <cstring>
#include <string>

#include <dirent.h>
#include <signal.h>
#include <sys/stat.h>
#include <sys/wait.h>
#include <unistd.h>

#include "src/crown/telemetry/CrashRecord.h"

namespace {
    int failures = 0;

    void check(bool ok, const std::string &what) {
        std::printf("%s  %s\n", ok ? "ok  " : "FAIL", what.c_str());
        if (!ok) ++failures;
    }

    std::string readAll(const std::string &path) {
        std::string data;
        if (FILE *file = std::fopen(path.c_str(), "rb")) {
            char buf[4096];
            size_t n;
            while ((n = std::fread(buf, 1, sizeof(buf), file)) > 0) data.append(buf, n);
            std::fclose(file);
        }
        return data;
    }

    int countFiles(const std::string &dir) {
        int n = 0;
        if (DIR *d = opendir(dir.c_str())) {
            while (dirent *e = readdir(d)) {
                if (e->d_name[0] != '.') ++n;
            }
            closedir(d);
        }
        return n;
    }

    // A volatile pointer the compiler cannot see is null: a plain null store becomes a trap (SIGILL) at -O2.
    int *volatile g_null = nullptr;

    __attribute__((noinline)) void crashNull() { *g_null = 1; }

    // Runs mode in a child with the handler armed in dir; returns the child's wait status.
    int runChild(const std::string &dir, const char *id, const std::string &mode, bool room) {
        const pid_t pid = fork();
        if (pid == 0) {
            Crown::CrashRecord::Prepare(id, "1.0.0-pre.7");
            Crown::CrashRecord::SetRoom(room);
            if (!Crown::CrashRecord::ArmPosix(dir.c_str())) _exit(90);
            if (mode == "segv") crashNull();
            if (mode == "abort") std::abort();
            if (mode == "fpe") raise(SIGFPE);
            _exit(91);
        }
        int status = 0;
        waitpid(pid, &status, 0);
        return status;
    }

    void scenario(const std::string &root, const std::string &mode, int signal, const char *self) {
        const std::string dir = root + "/" + mode;
        mkdir(dir.c_str(), 0700);
        const char *id = "3f2504e0-4f89-11d3-9a0c-0305e82c3301";
        const int status = runChild(dir, id, mode, true);
        check(WIFSIGNALED(status) && WTERMSIG(status) == signal,
              mode + ": the child still dies of signal " + std::to_string(signal));
        const std::string record = readAll(dir + "/crash-" + id + ".json");
        std::printf("      %s\n", record.c_str());
        check(record.rfind("{\"v\":1,\"id\":\"3f2504e0-4f89-11d3-9a0c-0305e82c3301\",\"t\":", 0) == 0, mode + ": a record with v and id");
        check(record.find("\"signal\":" + std::to_string(signal)) != std::string::npos, mode + ": the signal's number");
        check((record.find("\"abort\":true") != std::string::npos) == (signal == SIGABRT), mode + ": abort only for SIGABRT");
        check(record.find("\"vn\":\"1.0.0-pre.7\"") != std::string::npos && record.find("\"uptime_s\":") != std::string::npos,
              mode + ": vn and uptime_s");
        const char *base = std::strrchr(self, '/');
        const std::string module = std::string("{\"module\":\"") + (base != nullptr ? base + 1 : self) + "\"";
        check(record.find(module) != std::string::npos, mode + ": frames of the crashing binary, by file name");
        check(record.find("\"module\":\"/") == std::string::npos, mode + ": no paths");
        check(std::string(Crown::CrashRecord::BuildId()).size() >= 32 &&
                  record.find(std::string("\"build_id\":\"") + Crown::CrashRecord::BuildId() + "\"") != std::string::npos,
              mode + ": the build-id of this binary on its frames");
        check(countFiles(dir) == 1, mode + ": no half-written file left");
    }
} // namespace

int main(int, char **argv) {
    char templ[] = "/tmp/crown-crash-XXXXXX";
    const char *root = mkdtemp(templ);
    if (root == nullptr) return 2;
    Crown::CrashRecord::Prepare("parent", "");
    std::printf("      build-id %s\n", Crown::CrashRecord::BuildId());
    scenario(root, "segv", SIGSEGV, argv[0]);
    scenario(root, "abort", SIGABRT, argv[0]);
    scenario(root, "fpe", SIGFPE, argv[0]);

    const std::string full = std::string(root) + "/full";
    mkdir(full.c_str(), 0700);
    const int status = runChild(full, "11111111-2222-3333-4444-555555555555", "segv", false);
    check(WIFSIGNALED(status) && WTERMSIG(status) == SIGSEGV && countFiles(full) == 0,
          "a full folder: no record, the crash is still the OS's");

    std::printf("%s: %d failed\n", failures == 0 ? "PASS" : "FAIL", failures);
    return failures == 0 ? 0 : 1;
}
