//! Explicit relaunch only. The caller owns visibility and runs on the UI thread.
use slint::winit_030::{
    WinitWindowAccessor,
    winit::raw_window_handle::{HasWindowHandle, RawWindowHandle},
};

pub(super) fn raise(window: &slint::Window) {
    window.with_winit_window(|native| {
        // AppKit checks visibility after deminiaturizing the NSWindow.
        #[cfg(not(target_os = "macos"))]
        if native.is_visible() == Some(false) {
            return;
        }
        let Ok(handle) = native.window_handle() else {
            return;
        };
        match handle.as_raw() {
            #[cfg(target_os = "linux")]
            RawWindowHandle::Xlib(_) | RawWindowHandle::Wayland(_) => {
                // Both focus and restore send _NET_ACTIVE_WINDOW on X11.
                // Wayland can ignore both requests without an activation token.
                if let RawWindowHandle::Xlib(x11) = handle.as_raw()
                    && active_transient(x11.window as u32)
                {
                    return;
                }
                if native.is_minimized() == Some(true) {
                    native.set_minimized(false);
                } else {
                    native.focus_window();
                }
            }
            #[cfg(windows)]
            RawWindowHandle::Win32(win) => {
                use windows_sys::Win32::UI::WindowsAndMessaging::{
                    GWL_STYLE, GetWindowLongW, SetForegroundWindow, WS_DISABLED,
                };

                let hwnd = win.hwnd.get() as _;
                // SAFETY: the borrowed HWND remains live throughout this callback.
                // A modal picker disables its owner. Leave it alone even on restore.
                unsafe {
                    let style = GetWindowLongW(hwnd, GWL_STYLE) as u32;
                    if style == 0 || style & WS_DISABLED != 0 {
                        return;
                    }
                    native.set_minimized(false);
                    // winit 0.30.13 focus_window synthesizes Alt on Windows.
                    // Ask Windows directly and accept a denied foreground request.
                    SetForegroundWindow(hwnd);
                }
            }
            #[cfg(target_os = "macos")]
            RawWindowHandle::AppKit(view) => {
                unsafe extern "C" {
                    fn crown_raise_window(view: *mut std::ffi::c_void);
                }
                // SAFETY: the main-thread handle borrows a live NSView for this call.
                unsafe { crown_raise_window(view.ns_view.as_ptr()) }
            }
            _ => {}
        }
    });
}

#[cfg(target_os = "linux")]
fn active_transient(owner: u32) -> bool {
    use x11rb::{
        connection::Connection,
        protocol::xproto::{AtomEnum, ConnectionExt},
    };

    // The portal runs in a separate process. Check only the active window's
    // owner, leaving the final activation decision to the window manager.
    let Ok((conn, screen)) = x11rb::connect(None) else {
        return true;
    };
    let property = |window, atom: u32| {
        conn.get_property(false, window, atom, AtomEnum::WINDOW, 0, 1)
            .ok()?
            .reply()
            .ok()?
            .value32()?
            .next()
    };
    let root = conn.setup().roots[screen].root;
    let active = conn
        .intern_atom(true, b"_NET_ACTIVE_WINDOW")
        .ok()
        .and_then(|cookie| cookie.reply().ok())
        .and_then(|reply| property(root, reply.atom));
    active.is_some_and(|id| {
        id != 0 && id != owner && property(id, AtomEnum::WM_TRANSIENT_FOR.into()) == Some(owner)
    })
}
