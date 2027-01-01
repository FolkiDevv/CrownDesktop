#pragma once

#include <cstddef>
#include <cstdint>

// The crash record of the client (FolkiDevv/CrownDesktop#102): a crashing GUI process writes crash-<id>.json into the
// crash folder, and the next start hands it to the core as CrownTelemetryReportCrash{native_record} (#99 makes the
// crash event of it). The format, shared with #99:
//   {"v":1,"id":"<uuid>","t":<unix ms>,"uptime_s":N,"vn":"<version>",
//    "win_exception":"0xC0000005" (Windows) | "signal":11 (POSIX), "abort":true (qFatal, std::terminate, abort),
//    "frames":[{"module":"Crown.exe","rel_pc":"0x1a2b","build_id":"<hex>"}, ...]}   at most 30 frames, at most 64 KiB,
//   no paths, no text.
// build_id is BuildId(), on the frames of the client's own binary only: the backend finds the binary's symbols by it.
//
// Everything the handlers run is async-signal-safe in practice: no Qt, no allocation, static buffers, plain OS calls.
// The record is written once per process: aside as <name>.tmp, then renamed, so a reader never sees half a record.
struct _EXCEPTION_POINTERS;

namespace Crown::CrashRecord {
    constexpr int kMaxFrames = 30;
    constexpr std::size_t kMaxRecordBytes = 64 * 1024;

    // A frame of the record: the file name of the module without its path, and the pc's offset from the module's base.
    struct Frame {
        const char *module;
        std::uintptr_t relPc;
        // Of the client's own binary: the record names its build-id.
        bool own = false;
    };

    // What a crash says; an empty winException and a signal of 0 are left out of the record.
    struct Facts {
        const char *id;
        std::int64_t unixMs;
        std::int64_t uptimeS;
        const char *version;
        const char *winException;
        int signal;
        bool abort;
        const Frame *frames;
        int frameCount;
        // BuildId(); empty or null leaves it out.
        const char *buildId = nullptr;
    };

    // Renders the record into out (cap bytes). Returns its length, 0 when it does not fit. No allocation.
    std::size_t Render(const Facts &facts, char *out, std::size_t cap);

    // Main thread, at the start of the GUI, before any handler can run: the process's record id (a UUID), the client's
    // version and the start time for uptime_s. Until it runs no record is written (headless runs never call it).
    void Prepare(const char *id, const char *version);

    // Whether the folder has room for one more record (fewer than 10 files); the folder's owner keeps it current.
    void SetRoom(bool room);

    // The id Prepare was given, "" before.
    const char *Id();

    // The identity of this very binary, lower-case hex, read from its headers in memory by Prepare; "" before or when it
    // has none: on Windows the GUID and the age of its PDB (as Breakpad writes them), on Linux its GNU build-id, on macOS
    // its LC_UUID. The symbols of a release are stored under it (tools/symindex, docs/agents/release.md).
    const char *BuildId();

#ifdef _WIN32
    // From the exception filter of src/sys/windows/MiniDump.cpp, after the dump: writes the record into dir (the crash
    // folder) with the frames unwound from the exception's context. abort marks std::terminate and abort().
    void WriteWindows(const wchar_t *dir, _EXCEPTION_POINTERS *exception, bool abort);
    // From the Qt message handler at a qFatal, which on Windows ends the process without reaching the filter: a record
    // with abort and STATUS_FATAL_APP_EXIT, frames from here.
    void WriteFatal(const wchar_t *dir);
#else
    // Main thread, after Prepare: opens dir (the crash folder) and installs the handler of SIGSEGV, SIGBUS, SIGILL,
    // SIGFPE and SIGABRT. The alternate stack is the main thread's only: a stack overflow of another thread dies without
    // a record. The handler writes the record and gives the signal back to its default action, so the OS's core dump
    // still happens. qFatal and std::terminate end in abort(): SIGABRT, abort: true.
    bool ArmPosix(const char *dir);
#endif
} // namespace Crown::CrashRecord
