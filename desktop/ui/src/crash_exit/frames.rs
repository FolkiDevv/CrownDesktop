//! Capture only on the guarded thread. Keep raw PCs on its stack and defer
//! all output until the outer catch has classified the unwind.
use std::cell::Cell;
use std::ffi::c_void;
use std::io::{self, Write};
use std::panic;

const MAX: usize = 30;
const PREFIX: &[u8] = b"CROWN_UI_FRAMES_V1 ";
type Frames = [usize; MAX]; // Zero terminates a short list.

thread_local! {
    static PENDING: Cell<Option<Frames>> = const { Cell::new(None) };
}

pub(super) fn install() {
    PENDING.set(Some([0; MAX]));
    // The global hook must also silence the default printer on workers.
    // Only the thread armed above can enter the native stack walker.
    panic::set_hook(Box::new(|_| {
        let _ = PENDING.try_with(|slot| {
            if slot.take().is_some() {
                slot.set(Some(capture()));
            }
        });
    }));
}

pub(super) fn finish(escaped: bool) {
    if let (true, Some(frames)) = (escaped, PENDING.take()) {
        // A missing or closed pipe must not change the exit status.
        let _ = report(&frames, io::stderr());
    }
}

fn report(frames: &Frames, mut out: impl Write) -> io::Result<()> {
    if frames[0] == 0 {
        return Ok(());
    }
    // At most 16 hex digits and one separator or final LF per offset.
    const CAPACITY: usize = PREFIX.len() + MAX * 17;
    let mut line = [0; CAPACITY];
    let mut dst = &mut line[..];
    dst.write_all(PREFIX)?;
    for (i, &offset) in frames.iter().enumerate() {
        if offset == 0 {
            break;
        }
        if i != 0 {
            dst.write_all(b",")?;
        }
        write!(dst, "{offset:x}")?;
    }
    dst.write_all(b"\n")?;
    let used = CAPACITY - dst.len();
    out.write_all(&line[..used])
}

fn offsets(own: usize, pcs: &[*mut c_void], base: fn(*mut c_void) -> usize) -> Frames {
    let mut frames = [0; MAX];
    if own == 0 {
        return frames;
    }
    let mut count = 0;
    for &pc in pcs {
        if pc.addr() > own && base(pc) == own {
            frames[count] = pc.addr() - own;
            count += 1;
            if count == MAX {
                break;
            }
        }
    }
    frames
}

#[cfg(any(windows, target_os = "macos", all(target_os = "linux", target_env = "gnu")))]
fn capture() -> Frames {
    // This function is linked into the executable. Resolve its image by
    // address, so no file name, symbol or load address enters the report.
    let own = native::base(capture as *mut c_void);
    // Walk past foreign frames while bounding the work in the hook.
    let mut pcs = [std::ptr::null_mut(); 62];
    let count = native::walk(&mut pcs);
    offsets(own, &pcs[..count.min(pcs.len())], native::base)
}

#[cfg(not(any(windows, target_os = "macos", all(target_os = "linux", target_env = "gnu"))))]
fn capture() -> Frames {
    [0; MAX]
}

#[cfg(any(target_os = "macos", all(target_os = "linux", target_env = "gnu")))]
mod native {
    use super::c_void;

    pub(super) fn walk(pcs: &mut [*mut c_void]) -> usize {
        // SAFETY: the length counts writable pointer slots.
        unsafe { libc::backtrace(pcs.as_mut_ptr(), pcs.len() as i32).max(0) as usize }
    }

    pub(super) fn base(pc: *mut c_void) -> usize {
        // SAFETY: dladdr looks up the address without dereferencing it.
        // Dl_info contains only nullable pointers. Read the base on success.
        unsafe {
            let mut info: libc::Dl_info = std::mem::zeroed();
            if libc::dladdr(pc, &mut info) == 0 {
                return 0;
            }
            info.dli_fbase.addr()
        }
    }
}

#[cfg(windows)]
mod native {
    use super::c_void;
    use std::ptr;

    #[link(name = "kernel32")]
    unsafe extern "system" {
        fn RtlCaptureStackBackTrace(
            skip: u32,
            count: u32,
            pcs: *mut *mut c_void,
            hash: *mut u32,
        ) -> u16;
        fn GetModuleHandleExW(flags: u32, address: *const u16, module: *mut *mut c_void) -> i32;
    }

    pub(super) fn walk(pcs: &mut [*mut c_void]) -> usize {
        // SAFETY: the buffer holds count pointers. The hash is optional.
        let count = pcs.len() as u32;
        unsafe { RtlCaptureStackBackTrace(0, count, pcs.as_mut_ptr(), ptr::null_mut()) as usize }
    }

    pub(super) fn base(pc: *mut c_void) -> usize {
        const FROM_ADDRESS: u32 = 4;
        const UNCHANGED_REFCOUNT: u32 = 2;
        let mut module = ptr::null_mut();
        // SAFETY: FROM_ADDRESS interprets pc as an address, never a string.
        // We only compare the borrowed handle's numeric value.
        let flags = FROM_ADDRESS | UNCHANGED_REFCOUNT;
        if unsafe { GetModuleHandleExW(flags, pc.cast(), &mut module) } == 0 {
            return 0;
        }
        module.addr()
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn only_positive_offsets_in_our_image_in_walk_order() {
        let pcs = [0, 0xff, 0x100, 0x210, 0x120, 0x101, 0x300, 0x120]
            .map(std::ptr::without_provenance_mut);
        let base = |pc: *mut c_void| pc.addr() & !0xff;
        assert_eq!(offsets(0, &pcs, base), [0; MAX]);
        assert_eq!(offsets(0x100, &pcs, |_| 0), [0; MAX]);
        let frames = offsets(0x100, &pcs, base);
        assert_eq!(&frames[..4], &[0x20, 1, 0x20, 0]);
        let mut bytes = Vec::new();
        report(&frames, &mut bytes).unwrap();
        assert_eq!(bytes.strip_prefix(PREFIX), Some(&b"20,1,20\n"[..]));
    }

    #[test]
    fn empty_short_and_full_reports() {
        let mut bytes = Vec::new();
        report(&[0; MAX], &mut bytes).unwrap();
        assert!(bytes.is_empty());

        let mut single = [0; MAX];
        single[0] = 0xab;
        report(&single, &mut bytes).unwrap();
        assert_eq!(bytes.strip_prefix(PREFIX), Some(&b"ab\n"[..]));

        let pcs = [std::ptr::without_provenance_mut(5); 31];
        assert_eq!(offsets(1, &pcs, |_| 1), [4; 30]);
        bytes.clear();
        report(&[usize::MAX; 30], &mut bytes).unwrap();
        let hex = "f".repeat(usize::BITS as usize / 4);
        let expected = [hex.as_str(); 30].join(",") + "\n";
        assert_eq!(bytes.strip_prefix(PREFIX), Some(expected.as_bytes()));
    }

    // Isolate the process-wide hook and exit in a child of the test binary.
    // Always consume its pipes in memory, even on an assertion failure.
    #[test]
    fn guarded_exit() {
        const CASE: &str = "CROWN_UI_TEST_FRAMES";
        if let Ok(case) = std::env::var(CASE) {
            let args = ["CrownUI", "--catalog-stream"].map(String::from);
            if case != "control" {
                crate::crash_exit::guard(&args, || match case.as_str() {
                    "caught" => {
                        let _ = panic::catch_unwind(|| panic!("caught on main"));
                        let _ = std::thread::spawn(|| panic!("worker")).join();
                    }
                    "worker" => {
                        let err = std::thread::spawn(|| panic!("worker")).join().unwrap_err();
                        panic::resume_unwind(err);
                    }
                    "main" => panic!("synthetic private payload"),
                    _ => std::process::exit(2),
                });
            }
            std::process::exit(0);
        }

        let child = |case: &str| {
            std::process::Command::new(std::env::current_exe().unwrap())
                .args([
                    "--exact",
                    "crash_exit::frames::tests::guarded_exit",
                    "--nocapture",
                ])
                .env(CASE, case)
                .env("CROWN_UI_EXIT_REPORT", "1")
                .output()
                .unwrap()
        };
        let supported = cfg!(any(
            windows,
            target_os = "macos",
            all(target_os = "linux", target_env = "gnu")
        ));
        let control = child("control");
        assert!(control.status.success() && control.stderr.is_empty());
        for (case, status) in [("caught", 0), ("worker", 86), ("main", 86)] {
            let output = child(case);
            assert_eq!(output.status.code(), Some(status), "{case}");
            assert!(output.stdout == control.stdout, "{case}");
            if case != "main" || !supported {
                assert!(output.stderr.is_empty(), "{case}");
                continue;
            }
            let body = output.stderr.strip_prefix(b"CROWN_UI_FRAMES_V1 ").unwrap();
            let body = body.strip_suffix(b"\n").unwrap();
            let fields = body.split(|&b| b == b',');
            assert!((1..=30).contains(&fields.clone().count()));
            for field in fields {
                assert!((1..=16).contains(&field.len()) && field[0] != b'0');
                assert!(field.iter().all(|&b| matches!(b, b'0'..=b'9' | b'a'..=b'f')));
            }
        }
    }
}
