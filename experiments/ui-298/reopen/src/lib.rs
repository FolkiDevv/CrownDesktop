//! Adapter for the two winit probes. GPUI has its own reopen callback.
#![cfg(target_os = "macos")]

unsafe extern "C" {
    fn lab_register_reopen(show: extern "C" fn());
}

/// Call once from the main thread. The function must only enqueue a UI event.
pub fn install(show: extern "C" fn()) {
    // SAFETY: the handler is a static function with the same C ABI on both sides.
    unsafe { lab_register_reopen(show) }
}
