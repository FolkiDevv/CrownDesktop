#include "src/crown/telemetry/CrashRecord.h"

#include <atomic>
#include <cstring>
#include <type_traits>

#ifdef _WIN32
#ifndef WIN32_LEAN_AND_MEAN
#define WIN32_LEAN_AND_MEAN
#endif
#include <windows.h>
#else
#include <csignal>
#include <cstdio>
#include <ctime>
#include <dlfcn.h>
#ifdef __linux__
#include <elf.h>
#include <link.h>
#endif
#include <execinfo.h>
#include <fcntl.h>
#include <signal.h>
#include <stdlib.h>
#include <unistd.h>
#ifdef __APPLE__
#include <mach-o/dyld.h>
#include <mach-o/loader.h>
#include <pthread.h>
// <ucontext.h> is the deprecated API there and wants _XOPEN_SOURCE; ucontext_t itself lives here.
#include <sys/ucontext.h>
#else
#include <ucontext.h>
#endif
#endif

// No Qt and no allocation below Prepare: the handlers run on a faulting thread with a possibly corrupt heap. Every
// buffer is static; the record is written at most once per process, so nothing here is shared between two crashes.
namespace Crown::CrashRecord {
    namespace {
        constexpr std::size_t kIdCap = 40;
        constexpr std::size_t kVersionCap = 64;
        // 32 bytes in hex, the contract's longest build-id.
        constexpr std::size_t kBuildIdCap = 65;
        // A module's file name, UTF-8; longer names are cut.
        constexpr std::size_t kModuleCap = 256;
        // Raw pcs walked before the record's frames are picked: a POSIX handler's own frames come first.
        constexpr int kRawFrames = 64;

        char g_id[kIdCap] = "";
        char g_version[kVersionCap] = "";
        char g_buildId[kBuildIdCap] = "";
        // The client's own binary: its frames carry g_buildId.
        std::uintptr_t g_ownBase = 0;
        std::atomic<bool> g_prepared{false};
        std::atomic<bool> g_room{false};
        std::atomic<bool> g_written{false};

        char g_record[kMaxRecordBytes];
        char g_modules[kMaxFrames][kModuleCap];
        Frame g_frames[kMaxFrames];
        void *g_raw[kRawFrames];

        // The record's builder: appends into a fixed buffer and remembers an overflow instead of growing.
        struct Out {
            char *data;
            std::size_t cap;
            std::size_t len = 0;
            bool overflow = false;

            void put(char c) {
                if (len + 1 >= cap) {
                    overflow = true;
                    return;
                }
                data[len++] = c;
            }
            void put(const char *s) {
                for (; s != nullptr && *s != '\0'; ++s) put(*s);
            }
            void unsignedDec(std::uint64_t v) {
                char digits[24];
                int n = 0;
                do {
                    digits[n++] = static_cast<char>('0' + v % 10);
                    v /= 10;
                } while (v != 0);
                while (n > 0) put(digits[--n]);
            }
            void dec(std::int64_t v) {
                if (v < 0) {
                    put('-');
                    unsignedDec(static_cast<std::uint64_t>(-(v + 1)) + 1);
                } else {
                    unsignedDec(static_cast<std::uint64_t>(v));
                }
            }
            void hex(std::uint64_t v) {
                put("0x");
                hexDigits(v);
            }
            void hexDigits(std::uint64_t v) {
                static const char digits[] = "0123456789abcdef";
                char buf[20];
                int n = 0;
                do {
                    buf[n++] = digits[v & 0xF];
                    v >>= 4;
                } while (v != 0);
                while (n > 0) put(buf[--n]);
            }
            // A JSON string: quotes, backslashes and control characters escaped; other bytes as they are (UTF-8).
            void str(const char *s) {
                static const char digits[] = "0123456789abcdef";
                put('"');
                for (; s != nullptr && *s != '\0'; ++s) {
                    const auto c = static_cast<unsigned char>(*s);
                    if (c == '"' || c == '\\') {
                        put('\\');
                        put(static_cast<char>(c));
                    } else if (c < 0x20) {
                        put("\\u00");
                        put(digits[c >> 4]);
                        put(digits[c & 0xF]);
                    } else {
                        put(static_cast<char>(c));
                    }
                }
                put('"');
            }
        };

        void copyCut(char *dst, std::size_t cap, const char *src) {
            std::size_t i = 0;
            for (; src != nullptr && src[i] != '\0' && i + 1 < cap; ++i) dst[i] = src[i];
            dst[i] = '\0';
        }

        // Appends bytes as lower-case hex to g_buildId, as far as it has room.
        void addBuildId(const unsigned char *bytes, std::size_t count) {
            static const char digits[] = "0123456789abcdef";
            std::size_t n = std::strlen(g_buildId);
            for (std::size_t i = 0; i < count && n + 2 < kBuildIdCap; ++i) {
                g_buildId[n++] = digits[bytes[i] >> 4];
                g_buildId[n++] = digits[bytes[i] & 0xF];
            }
            g_buildId[n] = '\0';
        }

        // The file name after the last separator: a record carries no paths.
        const char *baseName(const char *path) {
            const char *base = path;
            for (const char *p = path; p != nullptr && *p != '\0'; ++p) {
                if (*p == '/' || *p == '\\') base = p + 1;
            }
            return base;
        }

        // Claims the one record of this process.
        bool claim() {
            if (!g_prepared.load() || !g_room.load()) return false;
            bool expected = false;
            return g_written.compare_exchange_strong(expected, true);
        }

#ifdef _WIN32
        ULONGLONG g_startTick = 0;
        constexpr DWORD kStatusFatalAppExit = 0x40000015;
        CONTEXT g_unwind;

        std::int64_t unixMsNow() {
            FILETIME ft;
            GetSystemTimeAsFileTime(&ft);
            const ULONGLONG ticks = (static_cast<ULONGLONG>(ft.dwHighDateTime) << 32) | ft.dwLowDateTime;
            // 100 ns ticks since 1601-01-01.
            return static_cast<std::int64_t>((ticks - 116444736000000000ULL) / 10000ULL);
        }

        // The PDB 7.0 record of the binary's debug directory: GUID and age, in the form Breakpad names symbols by.
        void readBuildId() {
            const auto *base = reinterpret_cast<const unsigned char *>(GetModuleHandleW(nullptr));
            g_ownBase = reinterpret_cast<std::uintptr_t>(base);
            const auto *dos = reinterpret_cast<const IMAGE_DOS_HEADER *>(base);
            if (base == nullptr || dos->e_magic != IMAGE_DOS_SIGNATURE) return;
            const auto *nt = reinterpret_cast<const IMAGE_NT_HEADERS *>(base + dos->e_lfanew);
            if (nt->Signature != IMAGE_NT_SIGNATURE) return;
            const auto &debug = nt->OptionalHeader.DataDirectory[IMAGE_DIRECTORY_ENTRY_DEBUG];
            const auto *entries = reinterpret_cast<const IMAGE_DEBUG_DIRECTORY *>(base + debug.VirtualAddress);
            const std::size_t count = debug.VirtualAddress == 0 ? 0 : debug.Size / sizeof(IMAGE_DEBUG_DIRECTORY);
            for (std::size_t i = 0; i < count; ++i) {
                struct {
                    char magic[4];
                    GUID guid;
                    DWORD age;
                } pdb;
                if (entries[i].Type != IMAGE_DEBUG_TYPE_CODEVIEW || entries[i].SizeOfData < sizeof(pdb) ||
                    entries[i].AddressOfRawData == 0) {
                    continue;
                }
                std::memcpy(&pdb, base + entries[i].AddressOfRawData, sizeof(pdb));
                if (std::memcmp(pdb.magic, "RSDS", sizeof(pdb.magic)) != 0) continue;
                // The GUID's numbers read as numbers, its last eight bytes as they are, the age without leading zeros.
                const unsigned char numbers[] = {
                    static_cast<unsigned char>(pdb.guid.Data1 >> 24), static_cast<unsigned char>(pdb.guid.Data1 >> 16),
                    static_cast<unsigned char>(pdb.guid.Data1 >> 8),  static_cast<unsigned char>(pdb.guid.Data1),
                    static_cast<unsigned char>(pdb.guid.Data2 >> 8),  static_cast<unsigned char>(pdb.guid.Data2),
                    static_cast<unsigned char>(pdb.guid.Data3 >> 8),  static_cast<unsigned char>(pdb.guid.Data3)};
                addBuildId(numbers, sizeof(numbers));
                addBuildId(pdb.guid.Data4, sizeof(pdb.guid.Data4));
                Out out{g_buildId, sizeof(g_buildId), std::strlen(g_buildId)};
                out.hexDigits(pdb.age);
                g_buildId[out.len] = '\0';
                return;
            }
        }

        // The frames walk has stored so far: a fault inside the walk keeps them.
        int g_walked = 0;

        // The pcs from context on, by the unwind data of each module; a frame without it is a leaf (x64: the return
        // address on top of the stack; ARM64: the link register). Stops when the stack stops growing up.
        void walkUnguarded(const CONTEXT *context, void **pcs, int max) {
#if defined(_M_X64) || defined(_M_ARM64) || defined(__x86_64__) || defined(__aarch64__)
            if (context == nullptr) return;
            g_unwind = *context;
            bool nullCallTried = false;
            while (g_walked < max) {
#if defined(_M_X64) || defined(__x86_64__)
                const DWORD64 pc = g_unwind.Rip;
                const DWORD64 sp = g_unwind.Rsp;
#else
                const DWORD64 pc = g_unwind.Pc;
                const DWORD64 sp = g_unwind.Sp;
#endif
                if (pc == 0) {
                    // A call through a null pointer: its caller's return address is where a leaf's is.
                    if (g_walked != 0 || nullCallTried) break;
                    nullCallTried = true;
#if defined(_M_X64) || defined(__x86_64__)
                    if (sp == 0) break;
                    g_unwind.Rip = *reinterpret_cast<const DWORD64 *>(sp);
                    g_unwind.Rsp = sp + 8;
#else
                    g_unwind.Pc = g_unwind.Lr;
#endif
                    continue;
                }
                pcs[g_walked++] = reinterpret_cast<void *>(pc);
                DWORD64 imageBase = 0;
                PRUNTIME_FUNCTION function = RtlLookupFunctionEntry(pc, &imageBase, nullptr);
                if (function != nullptr) {
                    PVOID handlerData = nullptr;
                    DWORD64 establisher = 0;
                    RtlVirtualUnwind(UNW_FLAG_NHANDLER, imageBase, pc, function, &g_unwind, &handlerData, &establisher,
                                     nullptr);
                } else {
#if defined(_M_X64) || defined(__x86_64__)
                    if (sp == 0) break;
                    g_unwind.Rip = *reinterpret_cast<const DWORD64 *>(sp);
                    g_unwind.Rsp = sp + 8;
#else
                    if (g_unwind.Lr == pc) break;
                    g_unwind.Pc = g_unwind.Lr;
#endif
                }
#if defined(_M_X64) || defined(__x86_64__)
                if (g_unwind.Rsp <= sp) break;
#else
                if (g_unwind.Sp < sp || (g_unwind.Sp == sp && g_unwind.Pc == pc)) break;
#endif
            }
#else
            (void) context;
            g_walked = static_cast<int>(RtlCaptureStackBackTrace(0, static_cast<DWORD>(max), pcs, nullptr));
#endif
        }

        // A corrupt stack can fault the walk: inside the exception filter that would end the process before the record
        // and the message box. The frames found until then are kept.
        int walk(const CONTEXT *context, void **pcs, int max) {
            g_walked = 0;
#ifdef _MSC_VER
            __try {
                walkUnguarded(context, pcs, max);
            } __except (EXCEPTION_EXECUTE_HANDLER) {
            }
#else
            walkUnguarded(context, pcs, max);
#endif
            return g_walked;
        }

        // module + rel_pc of each pc, from the module that holds it.
        int resolve(void *const *pcs, int count) {
            int n = 0;
            for (int i = 0; i < count && n < kMaxFrames; ++i) {
                const auto pc = reinterpret_cast<std::uintptr_t>(pcs[i]);
                HMODULE module = nullptr;
                g_modules[n][0] = '\0';
                std::uintptr_t base = 0;
                if (GetModuleHandleExW(GET_MODULE_HANDLE_EX_FLAG_FROM_ADDRESS | GET_MODULE_HANDLE_EX_FLAG_UNCHANGED_REFCOUNT,
                                       static_cast<LPCWSTR>(pcs[i]), &module) &&
                    module != nullptr) {
                    base = reinterpret_cast<std::uintptr_t>(module);
                    static wchar_t path[MAX_PATH];
                    const DWORD length = GetModuleFileNameW(module, path, MAX_PATH);
                    if (length > 0 && length < MAX_PATH) {
                        const wchar_t *name = path;
                        for (const wchar_t *p = path; *p != L'\0'; ++p) {
                            if (*p == L'\\' || *p == L'/') name = p + 1;
                        }
                        const int written = WideCharToMultiByte(CP_UTF8, 0, name, -1, g_modules[n],
                                                                static_cast<int>(kModuleCap) - 1, nullptr, nullptr);
                        if (written <= 0) g_modules[n][0] = '\0';
                        g_modules[n][kModuleCap - 1] = '\0';
                    }
                }
                if (g_modules[n][0] == '\0') copyCut(g_modules[n], kModuleCap, "?");
                // A pc in no module carries no offset: its raw value could be stack data of a corrupt walk.
                g_frames[n] = Frame{g_modules[n], base != 0 ? pc - base : 0, base != 0 && base == g_ownBase};
                ++n;
            }
            return n;
        }

        void appendW(wchar_t *dst, std::size_t cap, const wchar_t *src) {
            std::size_t len = 0;
            while (len < cap && dst[len] != L'\0') ++len;
            for (; src != nullptr && *src != L'\0' && len + 1 < cap; ++src) dst[len++] = *src;
            if (len < cap) dst[len] = L'\0';
        }

        void writeFile(const wchar_t *dir, const char *data, std::size_t size) {
            static wchar_t finalPath[MAX_PATH];
            static wchar_t tmpPath[MAX_PATH];
            static wchar_t idW[kIdCap];
            if (dir == nullptr || *dir == L'\0' || lstrlenW(dir) > MAX_PATH - 64) return;
            for (std::size_t i = 0; i < kIdCap; ++i) {
                idW[i] = static_cast<wchar_t>(static_cast<unsigned char>(g_id[i]));
                if (g_id[i] == '\0') break;
            }
            finalPath[0] = L'\0';
            appendW(finalPath, MAX_PATH, dir);
            appendW(finalPath, MAX_PATH, L"\\crash-");
            appendW(finalPath, MAX_PATH, idW);
            appendW(finalPath, MAX_PATH, L".json");
            tmpPath[0] = L'\0';
            appendW(tmpPath, MAX_PATH, finalPath);
            appendW(tmpPath, MAX_PATH, L".tmp");

            const HANDLE file = CreateFileW(tmpPath, GENERIC_WRITE, 0, nullptr, CREATE_ALWAYS, FILE_ATTRIBUTE_NORMAL, nullptr);
            if (file == INVALID_HANDLE_VALUE) return;
            DWORD written = 0;
            const BOOL ok = WriteFile(file, data, static_cast<DWORD>(size), &written, nullptr);
            FlushFileBuffers(file);
            CloseHandle(file);
            if (!ok || written != size || !MoveFileExW(tmpPath, finalPath, MOVEFILE_REPLACE_EXISTING)) DeleteFileW(tmpPath);
        }

        void hex8(char out[11], DWORD code) {
            static const char digits[] = "0123456789ABCDEF";
            out[0] = '0';
            out[1] = 'x';
            for (int i = 0; i < 8; ++i) out[2 + i] = digits[(code >> ((7 - i) * 4)) & 0xF];
            out[10] = '\0';
        }

        void writeFromContext(const wchar_t *dir, const CONTEXT *context, DWORD code, bool abort) {
            const int raw = walk(context, g_raw, kRawFrames);
            const int frames = resolve(g_raw, raw);
            char exception[11];
            hex8(exception, code);
            const Facts facts{g_id,     unixMsNow(), static_cast<std::int64_t>((GetTickCount64() - g_startTick) / 1000),
                              g_version, exception,  0,
                              abort,    g_frames,    frames, g_buildId};
            const std::size_t size = Render(facts, g_record, sizeof(g_record));
            if (size > 0) writeFile(dir, g_record, size);
        }
#else
        std::int64_t g_startMonoS = 0;
        int g_dirFd = -1;
        constexpr int kSignals[] = {SIGSEGV, SIGBUS, SIGILL, SIGFPE, SIGABRT};
        // The alternate stack: a stack overflow leaves nothing of the thread's own.
        constexpr std::size_t kAltStackBytes = 128 * 1024;

#ifdef __linux__
        // The first object is the program itself. Its load address is the lowest page it maps, dladdr's dli_fbase.
        int onObject(dl_phdr_info *info, std::size_t, void *) {
            std::uintptr_t base = UINTPTR_MAX;
            const auto page = static_cast<std::uintptr_t>(sysconf(_SC_PAGESIZE));
            for (int i = 0; i < info->dlpi_phnum; ++i) {
                const auto &header = info->dlpi_phdr[i];
                const std::uintptr_t start = info->dlpi_addr + header.p_vaddr;
                if (header.p_type == PT_LOAD && (start & ~(page - 1)) < base) base = start & ~(page - 1);
                if (header.p_type != PT_NOTE || g_buildId[0] != '\0') continue;
                const auto *note = reinterpret_cast<const unsigned char *>(start);
                const unsigned char *end = note + header.p_memsz;
                while (static_cast<std::size_t>(end - note) >= sizeof(ElfW(Nhdr))) {
                    ElfW(Nhdr) head;
                    std::memcpy(&head, note, sizeof(head));
                    const unsigned char *name = note + sizeof(head);
                    const std::size_t nameSize = (static_cast<std::size_t>(head.n_namesz) + 3) & ~std::size_t{3};
                    const std::size_t descSize = (static_cast<std::size_t>(head.n_descsz) + 3) & ~std::size_t{3};
                    if (static_cast<std::size_t>(end - name) < nameSize + descSize) break;
                    if (head.n_type == NT_GNU_BUILD_ID && head.n_namesz == 4 && std::memcmp(name, "GNU", 4) == 0) {
                        addBuildId(name + nameSize, head.n_descsz);
                        break;
                    }
                    note = name + nameSize + descSize;
                }
            }
            g_ownBase = base;
            return 1;
        }

        void readBuildId() { dl_iterate_phdr(onObject, nullptr); }
#elif defined(__APPLE__)
        // The first image is the program itself.
        void readBuildId() {
            const auto *header = reinterpret_cast<const mach_header_64 *>(_dyld_get_image_header(0));
            g_ownBase = reinterpret_cast<std::uintptr_t>(header);
            if (header == nullptr || header->magic != MH_MAGIC_64) return;
            const auto *command = reinterpret_cast<const unsigned char *>(header + 1);
            for (std::uint32_t i = 0; i < header->ncmds; ++i) {
                const auto *load = reinterpret_cast<const load_command *>(command);
                if (load->cmd == LC_UUID) {
                    addBuildId(reinterpret_cast<const uuid_command *>(command)->uuid, 16);
                    return;
                }
                command += load->cmdsize;
            }
        }
#else
        void readBuildId() {}
#endif

        std::int64_t clockMs(clockid_t clock) {
            timespec ts{};
            clock_gettime(clock, &ts);
            return static_cast<std::int64_t>(ts.tv_sec) * 1000 + ts.tv_nsec / 1000000;
        }

#if defined(__APPLE__) && defined(__aarch64__)
        // The arm64 thread-state accessors (<mach/arm/_structs.h>) return uintptr_t where the state is opaque and the
        // __uint64_t field itself where it is not: unsigned long against unsigned long long, which reinterpret_cast
        // refuses. A pointer is accepted too, should an SDK hand one out.
        template <typename T> std::uintptr_t toAddress(T value) {
            if constexpr (std::is_pointer_v<T>) {
                return reinterpret_cast<std::uintptr_t>(value);
            } else {
                static_assert(std::is_integral_v<T>, "thread-state accessor returned neither an integer nor a pointer");
                return static_cast<std::uintptr_t>(value);
            }
        }
#endif

        // The pc the signal interrupted, to drop the handler's own frames from the walk; 0 where unknown.
        std::uintptr_t interruptedPc(void *context) {
            if (context == nullptr) return 0;
            [[maybe_unused]] auto *uc = static_cast<ucontext_t *>(context);
#if defined(__linux__) && defined(__x86_64__)
            return static_cast<std::uintptr_t>(uc->uc_mcontext.gregs[REG_RIP]);
#elif defined(__linux__) && defined(__aarch64__)
            return static_cast<std::uintptr_t>(uc->uc_mcontext.pc);
#elif defined(__APPLE__) && defined(__x86_64__)
            return static_cast<std::uintptr_t>(uc->uc_mcontext->__ss.__rip);
#elif defined(__APPLE__) && defined(__aarch64__)
#ifdef __darwin_arm_thread_state64_get_pc
            // Where there is pointer authentication, the accessor authenticates the signed pc.
            return toAddress(__darwin_arm_thread_state64_get_pc(uc->uc_mcontext->__ss));
#else
            return static_cast<std::uintptr_t>(uc->uc_mcontext->__ss.__pc);
#endif
#else
            return 0;
#endif
        }

        int resolve(void *const *pcs, int count) {
            int n = 0;
            for (int i = 0; i < count && n < kMaxFrames; ++i) {
                Dl_info info{};
                std::uintptr_t base = 0;
                g_modules[n][0] = '\0';
                if (dladdr(pcs[i], &info) != 0) {
                    base = reinterpret_cast<std::uintptr_t>(info.dli_fbase);
                    copyCut(g_modules[n], kModuleCap, baseName(info.dli_fname));
                }
                if (g_modules[n][0] == '\0') copyCut(g_modules[n], kModuleCap, "?");
                const auto pc = reinterpret_cast<std::uintptr_t>(pcs[i]);
                g_frames[n] = Frame{g_modules[n], base != 0 && pc >= base ? pc - base : 0, base != 0 && base == g_ownBase};
                ++n;
            }
            return n;
        }

        void writeFile(const char *data, std::size_t size) {
            static char name[kIdCap + 16];
            static char tmp[kIdCap + 24];
            name[0] = '\0';
            std::strcat(name, "crash-");
            std::strcat(name, g_id);
            std::strcat(name, ".json");
            tmp[0] = '\0';
            std::strcat(tmp, name);
            std::strcat(tmp, ".tmp");
            const int fd = openat(g_dirFd, tmp, O_WRONLY | O_CREAT | O_TRUNC | O_CLOEXEC, 0600);
            if (fd < 0) return;
            std::size_t done = 0;
            while (done < size) {
                const ssize_t n = write(fd, data + done, size - done);
                if (n <= 0) break;
                done += static_cast<std::size_t>(n);
            }
            fsync(fd);
            close(fd);
            if (done != size || renameat(g_dirFd, tmp, g_dirFd, name) != 0) unlinkat(g_dirFd, tmp, 0);
        }

#ifdef __APPLE__
        // macOS: backtrace() stops at the alternate stack (it walks only inside the thread's own stack bounds), so the
        // interrupted thread's frame pointers are walked from the signal's context, inside its stack.
        int appleWalk(void *context, void **pcs, int max) {
            if (context == nullptr) return 0;
            auto *uc = static_cast<ucontext_t *>(context);
            std::uintptr_t fp = 0;
#if defined(__x86_64__)
            fp = static_cast<std::uintptr_t>(uc->uc_mcontext->__ss.__rbp);
#elif defined(__aarch64__)
#ifdef __darwin_arm_thread_state64_get_fp
            fp = toAddress(__darwin_arm_thread_state64_get_fp(uc->uc_mcontext->__ss));
#else
            fp = static_cast<std::uintptr_t>(uc->uc_mcontext->__ss.__fp);
#endif
#endif
            const pthread_t self = pthread_self();
            const auto top = reinterpret_cast<std::uintptr_t>(pthread_get_stackaddr_np(self));
            const std::uintptr_t bottom = top - pthread_get_stacksize_np(self);
            int n = 0;
            const std::uintptr_t pc = interruptedPc(context);
            if (pc != 0) {
                pcs[n++] = reinterpret_cast<void *>(pc);
            } else {
                // A call through a null pointer: its caller is where a leaf's return address is.
                std::uintptr_t caller = 0;
#if defined(__x86_64__)
                const auto sp = static_cast<std::uintptr_t>(uc->uc_mcontext->__ss.__rsp);
                if (sp >= bottom && sp + sizeof(std::uintptr_t) <= top) caller = *reinterpret_cast<const std::uintptr_t *>(sp);
#elif defined(__aarch64__)
#ifdef __darwin_arm_thread_state64_get_lr
                caller = toAddress(__darwin_arm_thread_state64_get_lr(uc->uc_mcontext->__ss));
#else
                caller = static_cast<std::uintptr_t>(uc->uc_mcontext->__ss.__lr);
#endif
#endif
                if (caller != 0) pcs[n++] = reinterpret_cast<void *>(caller);
            }
            while (n < max && fp >= bottom && fp + 2 * sizeof(std::uintptr_t) <= top && (fp & (sizeof(void *) - 1)) == 0) {
                const auto *frame = reinterpret_cast<const std::uintptr_t *>(fp);
                const std::uintptr_t next = frame[0];
                const std::uintptr_t ret = frame[1];
                if (ret == 0) break;
                pcs[n++] = reinterpret_cast<void *>(ret);
                if (next <= fp) break;
                fp = next;
            }
            return n;
        }
#endif

        void onSignal(int signal, siginfo_t *, void *context) {
            if (claim()) {
#ifdef __APPLE__
                int raw = appleWalk(context, g_raw, kRawFrames - 1);
#else
                int raw = backtrace(g_raw, kRawFrames);
#endif
                // Start at the interrupted frame: the ones before it are this handler and the signal trampoline.
                const std::uintptr_t pc = interruptedPc(context);
                int from = 0;
                if (pc != 0) {
                    from = -1;
                    for (int i = 0; i < raw; ++i) {
                        if (reinterpret_cast<std::uintptr_t>(g_raw[i]) == pc) {
                            from = i;
                            break;
                        }
                    }
                    if (from < 0) {
                        // The walk lost the interrupted frame (frame pointers skip it): put it first, then the rest.
                        if (raw == kRawFrames) --raw;
                        for (int i = raw; i > 0; --i) g_raw[i] = g_raw[i - 1];
                        g_raw[0] = reinterpret_cast<void *>(pc);
                        ++raw;
                        from = 0;
                    }
                }
                const int frames = resolve(g_raw + from, raw - from);
                const Facts facts{g_id,    clockMs(CLOCK_REALTIME), (clockMs(CLOCK_MONOTONIC) / 1000) - g_startMonoS,
                                  g_version, nullptr,               signal,
                                  signal == SIGABRT, g_frames,      frames, g_buildId};
                const std::size_t size = Render(facts, g_record, sizeof(g_record));
                if (size > 0) writeFile(g_record, size);
            }
            // SA_RESETHAND gave the signal its default action back: raised again, it ends the process as it would have
            // without this handler (with the OS's core dump), once this handler returns.
            raise(signal);
        }
#endif
    } // namespace

    std::size_t Render(const Facts &facts, char *out, std::size_t cap) {
        Out o{out, cap};
        o.put("{\"v\":1,\"id\":");
        o.str(facts.id);
        o.put(",\"t\":");
        o.dec(facts.unixMs);
        o.put(",\"uptime_s\":");
        o.dec(facts.uptimeS < 0 ? 0 : facts.uptimeS);
        o.put(",\"vn\":");
        o.str(facts.version);
        if (facts.winException != nullptr && *facts.winException != '\0') {
            o.put(",\"win_exception\":");
            o.str(facts.winException);
        }
        if (facts.signal != 0) {
            o.put(",\"signal\":");
            o.dec(facts.signal);
        }
        if (facts.abort) o.put(",\"abort\":true");
        o.put(",\"frames\":[");
        const int count = facts.frameCount < kMaxFrames ? facts.frameCount : kMaxFrames;
        for (int i = 0; i < count; ++i) {
            if (i > 0) o.put(',');
            o.put("{\"module\":");
            o.str(baseName(facts.frames[i].module));
            o.put(",\"rel_pc\":\"");
            o.hex(facts.frames[i].relPc);
            o.put('"');
            if (facts.frames[i].own && facts.buildId != nullptr && *facts.buildId != '\0') {
                o.put(",\"build_id\":");
                o.str(facts.buildId);
            }
            o.put('}');
        }
        o.put("]}");
        if (o.overflow) return 0;
        out[o.len] = '\0';
        return o.len;
    }

    void Prepare(const char *id, const char *version) {
        copyCut(g_id, kIdCap, id);
        copyCut(g_version, kVersionCap, version);
        g_buildId[0] = '\0';
        readBuildId();
#ifdef _WIN32
        g_startTick = GetTickCount64();
#else
        g_startMonoS = clockMs(CLOCK_MONOTONIC) / 1000;
#endif
        g_prepared.store(g_id[0] != '\0');
    }

    void SetRoom(bool room) { g_room.store(room); }

    const char *Id() { return g_id; }

    const char *BuildId() { return g_buildId; }

#ifdef _WIN32
    void WriteWindows(const wchar_t *dir, _EXCEPTION_POINTERS *exception, bool abort) {
        if (exception == nullptr || !claim()) return;
        const EXCEPTION_RECORD *record = exception->ExceptionRecord;
        writeFromContext(dir, exception->ContextRecord, record != nullptr ? record->ExceptionCode : 0, abort);
    }

    void WriteFatal(const wchar_t *dir) {
        if (!claim()) return;
        static CONTEXT context;
        RtlCaptureContext(&context);
        writeFromContext(dir, &context, kStatusFatalAppExit, true);
    }
#else
    bool ArmPosix(const char *dir) {
        if (!g_prepared.load() || g_dirFd >= 0) return g_dirFd >= 0;
        g_dirFd = open(dir, O_RDONLY | O_DIRECTORY | O_CLOEXEC);
        if (g_dirFd < 0) return false;
        // The first backtrace() loads the unwinder (dlopen, malloc): here, not in the handler.
        void *warm[2];
        backtrace(warm, 2);
        Dl_info info{};
        dladdr(reinterpret_cast<void *>(&ArmPosix), &info);

        stack_t stack{};
        stack.ss_sp = malloc(kAltStackBytes);
        stack.ss_size = kAltStackBytes;
        if (stack.ss_sp != nullptr) sigaltstack(&stack, nullptr);

        struct sigaction action{};
        action.sa_sigaction = onSignal;
        sigemptyset(&action.sa_mask);
        action.sa_flags = SA_SIGINFO | SA_ONSTACK | SA_RESETHAND;
        for (const int signal : kSignals) sigaction(signal, &action, nullptr);
        return true;
    }
#endif
} // namespace Crown::CrashRecord
