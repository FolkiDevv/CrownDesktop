//! Short, independent voices. Leave space for jumps and impacts even when
//! the gem melody fills its five channels. No audio device is required.
use std::sync::{
    Arc,
    atomic::{AtomicUsize, Ordering},
};

macro_rules! pcm {
    ($name:literal) => {
        include_bytes!(concat!("../../../../res/crown/runner/", $name, ".pcm"))
    };
}
const SAMPLES: [&[u8]; 5] = [
    pcm!("jump"),
    pcm!("gem"),
    pcm!("shieldPickup"),
    pcm!("shieldBreak"),
    pcm!("hit"),
];
const MELODY: [f64; 8] = [1., 1.125, 1.25, 1.5, 1.667, 1.5, 1.25, 1.125];

fn pitch(raw: &[u8], rate: f64, volume: i32) -> Vec<u8> {
    if !raw.len().is_multiple_of(2) || rate < 1. || !rate.is_finite() {
        return Vec::new();
    }
    let n = ((raw.len() / 2) as f64 / rate) as usize;
    let mut result = Vec::with_capacity(n * 2);
    for i in 0..n {
        let pos = (i as f64 * rate) as usize * 2;
        let v = i16::from_le_bytes([raw[pos], raw[pos + 1]]);
        result
            .extend_from_slice(&((i32::from(v) * volume.clamp(0, 100) / 100) as i16).to_le_bytes())
    }
    result
}

struct Voice(Arc<AtomicUsize>);
impl Voice {
    fn acquire(counter: &Arc<AtomicUsize>, limit: usize) -> Option<Self> {
        counter
            .try_update(Ordering::Relaxed, Ordering::Relaxed, |n| {
                (n < limit).then_some(n + 1)
            })
            .ok()?;
        Some(Self(counter.clone()))
    }
}
impl Drop for Voice {
    fn drop(&mut self) {
        self.0.fetch_sub(1, Ordering::Relaxed);
    }
}

#[derive(Default)]
pub(super) struct Audio {
    gems: Arc<AtomicUsize>,
    effects: Arc<AtomicUsize>,
    note: usize,
}
impl Audio {
    pub(super) fn play(&mut self, sound: usize, volume: i32) {
        self.schedule(sound, volume, |slot, sample, rate| {
            std::thread::Builder::new()
                .name("runner-audio".into())
                .spawn(move || {
                    let _slot = slot;
                    output::play(pitch(sample, rate, volume))
                })
                .is_ok()
        });
    }

    fn schedule(
        &mut self,
        sound: usize,
        volume: i32,
        start: impl FnOnce(Voice, &'static [u8], f64) -> bool,
    ) {
        if sound == 4 {
            self.note = 0
        }
        if volume <= 0 {
            return;
        }
        let Some(&sample) = SAMPLES.get(sound) else {
            return;
        };
        let gem = sound == 1;
        let Some(slot) = (if gem {
            Voice::acquire(&self.gems, 5)
        } else {
            Voice::acquire(&self.effects, 3)
        }) else {
            return;
        };
        let rate = if gem { MELODY[self.note] } else { 1. };
        if start(slot, sample, rate) && gem {
            self.note = (self.note + 1) % MELODY.len()
        }
    }
}

#[cfg(target_os = "macos")]
mod output {
    use std::{ffi::c_void, ptr::null_mut, time::Duration};
    type Handle = *mut c_void;
    #[repr(C)]
    struct Format {
        rate: f64,
        id: u32,
        flags: u32,
        packet: u32,
        frames: u32,
        bytes: u32,
        channels: u32,
        bits: u32,
        reserved: u32,
    }
    // Only the leading members of AudioQueueBuffer are accessed by the caller.
    #[repr(C)]
    struct Buffer {
        capacity: u32,
        data: *mut u8,
        len: u32,
    }
    #[link(name = "AudioToolbox", kind = "framework")]
    unsafe extern "C" {
        fn AudioQueueNewOutput(
            format: *const Format,
            callback: extern "C" fn(Handle, Handle, *mut Buffer),
            user: Handle,
            run_loop: Handle,
            mode: Handle,
            flags: u32,
            queue: *mut Handle,
        ) -> i32;
        fn AudioQueueAllocateBuffer(queue: Handle, bytes: u32, buffer: *mut *mut Buffer) -> i32;
        fn AudioQueueEnqueueBuffer(
            queue: Handle,
            buffer: *mut Buffer,
            n: u32,
            descs: Handle,
        ) -> i32;
        fn AudioQueueStart(queue: Handle, start: Handle) -> i32;
        fn AudioQueueDispose(queue: Handle, immediate: u8) -> i32;
    }
    extern "C" fn completed(_: Handle, _: Handle, _: *mut Buffer) {}
    pub(super) fn play(pcm: Vec<u8>) {
        let format = Format {
            rate: 48000.,
            id: u32::from_be_bytes(*b"lpcm"),
            flags: 12,
            packet: 2,
            frames: 1,
            bytes: 2,
            channels: 1,
            bits: 16,
            reserved: 0,
        };
        let mut q = null_mut();
        let mut b = null_mut();
        // SAFETY: the queue owns the buffer. Its callback captures no Rust data.
        // The allocated size matches the copy and disposal waits for the queue.
        unsafe {
            if AudioQueueNewOutput(
                &format,
                completed,
                null_mut(),
                null_mut(),
                null_mut(),
                0,
                &mut q,
            ) != 0
            {
                return;
            }
            if AudioQueueAllocateBuffer(q, pcm.len() as u32, &mut b) == 0 {
                std::ptr::copy_nonoverlapping(pcm.as_ptr(), (*b).data, pcm.len());
                (*b).len = pcm.len() as u32;
                if AudioQueueEnqueueBuffer(q, b, 0, null_mut()) == 0
                    && AudioQueueStart(q, null_mut()) == 0
                {
                    std::thread::sleep(Duration::from_millis(pcm.len() as u64 / 96 + 60))
                }
            }
            AudioQueueDispose(q, 1);
        }
    }
}

#[cfg(target_os = "windows")]
mod output {
    use std::{mem::size_of, ptr::null_mut};
    #[repr(C, packed)]
    struct Format {
        tag: u16,
        channels: u16,
        rate: u32,
        bytes: u32,
        align: u16,
        bits: u16,
        extra: u16,
    }
    #[repr(C)]
    struct Header {
        data: *mut u8,
        len: u32,
        recorded: u32,
        user: usize,
        flags: u32,
        loops: u32,
        next: *mut Header,
        reserved: usize,
    }
    #[link(name = "winmm")]
    unsafe extern "system" {
        fn waveOutOpen(
            device: *mut usize,
            id: u32,
            fmt: *const Format,
            callback: usize,
            user: usize,
            flags: u32,
        ) -> u32;
        fn waveOutPrepareHeader(device: usize, h: *mut Header, size: u32) -> u32;
        fn waveOutWrite(device: usize, h: *mut Header, size: u32) -> u32;
        fn waveOutReset(device: usize) -> u32;
        fn waveOutUnprepareHeader(device: usize, h: *mut Header, size: u32) -> u32;
        fn waveOutClose(device: usize) -> u32;
    }
    #[link(name = "kernel32")]
    unsafe extern "system" {
        fn CreateEventW(attr: usize, manual: i32, initial: i32, name: usize) -> usize;
        fn ResetEvent(event: usize) -> i32;
        fn WaitForSingleObject(event: usize, millis: u32) -> u32;
        fn CloseHandle(event: usize) -> i32;
    }
    pub(super) fn play(mut pcm: Vec<u8>) {
        let format = Format {
            tag: 1,
            channels: 1,
            rate: 48000,
            bytes: 96000,
            align: 2,
            bits: 16,
            extra: 0,
        };
        let mut device = 0;
        let mut header = Box::new(Header {
            data: pcm.as_mut_ptr(),
            len: pcm.len() as u32,
            recorded: 0,
            user: 0,
            flags: 0,
            loops: 0,
            next: null_mut(),
            reserved: 0,
        });
        let size = size_of::<Header>() as u32;
        let h = std::ptr::from_mut(&mut *header);
        // SAFETY: the header and samples stay allocated until WinMM returns them.
        // Close per sound, never in thread-local teardown under the loader lock.
        unsafe {
            let done = CreateEventW(0, 0, 0, 0);
            if done == 0 {
                return;
            }
            if waveOutOpen(&mut device, u32::MAX, &format, done, 0, 0x50000) == 0 {
                if waveOutPrepareHeader(device, h, size) == 0 {
                    ResetEvent(done);
                    if waveOutWrite(device, h, size) != 0
                        || WaitForSingleObject(done, pcm.len() as u32 / 96 + 300) != 0
                        || std::ptr::read_volatile(&raw const (*h).flags) & 1 == 0
                    {
                        waveOutReset(device);
                    }
                    if waveOutUnprepareHeader(device, h, size) != 0 {
                        // A failing driver may still own the memory and signal its event.
                        std::mem::forget(header);
                        std::mem::forget(pcm);
                        return;
                    }
                }
                waveOutClose(device);
            }
            CloseHandle(done);
        }
    }
}

#[cfg(target_os = "linux")]
mod output {
    use std::{
        ffi::{c_char, c_void},
        ptr::{null, null_mut},
    };
    type Ptr = *mut c_void;
    #[repr(C)]
    struct Spec {
        format: i32,
        rate: u32,
        channels: u8,
    }
    #[repr(C)]
    struct Attr {
        max: u32,
        target: u32,
        pre: u32,
        min: u32,
        frag: u32,
    }
    type Open = unsafe extern "C" fn(
        *const c_char,
        *const c_char,
        i32,
        *const c_char,
        *const c_char,
        *const Spec,
        Ptr,
        *const Attr,
        *mut i32,
    ) -> Ptr;
    type Write = unsafe extern "C" fn(Ptr, *const u8, usize, *mut i32) -> i32;
    type Drain = unsafe extern "C" fn(Ptr, *mut i32) -> i32;
    type Free = unsafe extern "C" fn(Ptr);
    #[link(name = "dl")]
    unsafe extern "C" {
        fn dlopen(name: *const c_char, flags: i32) -> Ptr;
        fn dlsym(handle: Ptr, symbol: *const c_char) -> Ptr;
        fn dlclose(handle: Ptr) -> i32;
    }
    pub(super) fn play(pcm: Vec<u8>) {
        // SAFETY: resolve the exact libpulse-simple C signatures, use each pointer
        // while the module is loaded, and drain/free the stream before dlclose.
        unsafe {
            let lib = dlopen(c"libpulse-simple.so.0".as_ptr(), 2);
            if lib.is_null() {
                return;
            }
            let open = dlsym(lib, c"pa_simple_new".as_ptr());
            let write = dlsym(lib, c"pa_simple_write".as_ptr());
            let drain = dlsym(lib, c"pa_simple_drain".as_ptr());
            let free = dlsym(lib, c"pa_simple_free".as_ptr());
            if [open, write, drain, free].iter().all(|p| !p.is_null()) {
                let open = std::mem::transmute::<Ptr, Open>(open);
                let write = std::mem::transmute::<Ptr, Write>(write);
                let drain = std::mem::transmute::<Ptr, Drain>(drain);
                let free = std::mem::transmute::<Ptr, Free>(free);
                let spec = Spec {
                    format: 3,
                    rate: 48000,
                    channels: 1,
                };
                let attr = Attr {
                    max: u32::MAX,
                    target: 40 * 96,
                    pre: u32::MAX,
                    min: u32::MAX,
                    frag: u32::MAX,
                };
                let stream = open(
                    null(),
                    c"Crown".as_ptr(),
                    1,
                    null(),
                    c"Runner".as_ptr(),
                    &spec,
                    null_mut(),
                    &attr,
                    null_mut(),
                );
                if !stream.is_null() {
                    if write(stream, pcm.as_ptr(), pcm.len(), null_mut()) >= 0 {
                        drain(stream, null_mut());
                    }
                    free(stream)
                }
            }
            dlclose(lib);
        }
    }
}
#[cfg(not(any(target_os = "windows", target_os = "linux", target_os = "macos")))]
mod output {
    pub(super) fn play(_: Vec<u8>) {}
}

#[cfg(test)]
mod tests {
    use super::*;
    #[test]
    fn pitch_sample() {
        assert!(pitch(b"", 1., 100).is_empty());
        assert!(pitch(b"abc", 1., 100).is_empty());
        assert!(pitch(b"ab", 1.667, 100).is_empty());
        assert_eq!(pitch(b"aabbccdd", 1.5, 100), b"aabb");
        assert_eq!(pitch(SAMPLES[1], 1., 100).len(), 72000);
        assert_eq!(pitch(SAMPLES[1], 1.667, 100).len(), 43190);
        assert_eq!(
            pitch(&(-200i16).to_le_bytes(), 1., 40),
            (-80i16).to_le_bytes()
        );
    }
    #[test]
    fn silent_invalid_or_saturated_sounds_never_start_a_worker() {
        let mut audio = Audio::default();
        for (sound, volume) in [(0, 0), (1, -1), (SAMPLES.len(), 100), (usize::MAX, 50)] {
            audio.schedule(sound, volume, |_, _, _| panic!("unexpected audio work"));
        }
        let mut held = Vec::new();
        for sound in [1, 1, 1, 1, 1, 0, 2, 3] {
            audio.schedule(sound, 50, |slot, _, _| {
                held.push(slot);
                true
            });
        }
        assert_eq!(held.len(), 8);
        for sound in [1, 0, 2, 3] {
            audio.schedule(sound, 50, |_, _, _| panic!("busy voice was queued"));
        }
        assert_eq!(audio.note, 5);
        drop(held);
        assert_eq!(audio.gems.load(Ordering::Relaxed), 0);
        assert_eq!(audio.effects.load(Ordering::Relaxed), 0);
    }

    #[test]
    fn unavailable_output_or_failed_start_releases_each_voice() {
        let mut audio = Audio::default();
        let mut attempts = 0;
        for started in [false, true] {
            for _ in 0..16 {
                for sound in [0, 1] {
                    let note = audio.note;
                    audio.schedule(sound, 50, |_slot, sample, rate| {
                        attempts += 1;
                        if started {
                            // The worker prepared a sample, but opening the device failed.
                            assert!(!pitch(sample, rate, 50).is_empty());
                        }
                        started
                    });
                    assert_eq!(audio.gems.load(Ordering::Relaxed), 0);
                    assert_eq!(audio.effects.load(Ordering::Relaxed), 0);
                    if !started || sound == 0 {
                        assert_eq!(audio.note, note);
                    } else {
                        assert_eq!(audio.note, (note + 1) % MELODY.len());
                    }
                }
            }
        }
        assert_eq!(attempts, 64);
    }

    #[test]
    fn busy_voices() {
        let audio = Audio::default();
        let mut voices = vec![];
        for (n, counter) in [(5, &audio.gems), (3, &audio.effects)] {
            for _ in 0..n {
                voices.push(Voice::acquire(counter, n).unwrap())
            }
            assert!(Voice::acquire(counter, n).is_none());
        }
        drop(voices);
        assert!(Voice::acquire(&audio.gems, 5).is_some());
    }
}
