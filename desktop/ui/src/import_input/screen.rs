//! Single user-initiated read. Pixels stay in this process and are dropped
//! before returning any decoded text to the UI.
use super::input::MAX_PIXELS;
use image::GrayImage;
use std::sync::atomic::{AtomicBool, Ordering};

#[cfg(target_os = "macos")]
pub(super) fn capture(cancelled: &AtomicBool) -> Vec<GrayImage> {
    use std::ffi::c_void;
    struct Capture<'a> {
        cancelled: &'a AtomicBool,
        images: Vec<GrayImage>,
        remaining: usize,
    }
    unsafe extern "C" {
        fn crown_scan_displays(
            context: *mut c_void,
            active: extern "C" fn(*mut c_void) -> bool,
            consume: extern "C" fn(*mut c_void, usize, usize, *const u8) -> bool,
        ) -> bool;
    }
    // screen.m calls both functions synchronously on this worker only. Its
    // completion handlers never keep a pointer to the stack context.
    extern "C" fn active(ctx: *mut c_void) -> bool {
        let state = unsafe { &*ctx.cast::<Capture<'_>>() };
        !state.cancelled.load(Ordering::Acquire) && state.remaining > 0
    }
    extern "C" fn consume(ctx: *mut c_void, w: usize, h: usize, data: *const u8) -> bool {
        if !active(ctx) || data.is_null() || w > 16384 || h > 16384 {
            return false;
        }
        let state = unsafe { &mut *ctx.cast::<Capture<'_>>() };
        if w * h > state.remaining {
            return false;
        }
        // The CoreGraphics bitmap uses precisely one byte per pixel, no padding.
        let bytes = unsafe { std::slice::from_raw_parts(data, w * h) };
        let Some(image) = GrayImage::from_raw(w as u32, h as u32, bytes.to_vec()) else {
            return false;
        };
        state.remaining -= bytes.len();
        state.images.push(image);
        true
    }
    let mut state = Capture {
        cancelled,
        images: Vec::new(),
        remaining: MAX_PIXELS,
    };
    unsafe {
        crown_scan_displays(std::ptr::from_mut(&mut state).cast(), active, consume);
    }
    state.images
}

#[cfg(target_os = "linux")]
pub(super) fn supported() -> bool {
    // The Wayland Screenshot portal writes a file to disk. Don't leave
    // sensitive desktop contents behind or capture a partial XWayland root.
    std::env::var_os("WAYLAND_DISPLAY").is_none()
        && !std::env::var("XDG_SESSION_TYPE").is_ok_and(|s| s.eq_ignore_ascii_case("wayland"))
        && std::env::var_os("DISPLAY").is_some()
}

#[cfg(target_os = "linux")]
pub(super) fn capture(cancelled: &AtomicBool) -> Vec<GrayImage> {
    use x11rb::{connection::Connection, image::Image};
    let mut images = Vec::new();
    if !supported() {
        return images;
    }
    let Ok((conn, _)) = x11rb::connect(None) else {
        return images;
    };
    let mut remaining = MAX_PIXELS;
    for root in &conn.setup().roots {
        let (w, h) = (root.width_in_pixels, root.height_in_pixels);
        let pixels = usize::from(w) * usize::from(h);
        if cancelled.load(Ordering::Acquire) || pixels > remaining {
            break;
        }
        let Ok((frame, id)) = Image::get(&conn, root.root, 0, 0, w, h) else {
            continue;
        };
        let Some(visual) = root
            .allowed_depths
            .iter()
            .flat_map(|d| &d.visuals)
            .find(|v| v.visual_id == id)
        else {
            continue;
        };
        let masks = [visual.red_mask, visual.green_mask, visual.blue_mask];
        if masks.contains(&0) {
            continue;
        }
        let gray = GrayImage::from_fn(w.into(), h.into(), |x, y| {
            let px = frame.get_pixel(x as u16, y as u16);
            let [r, g, b] =
                masks.map(|mask| ((u64::from(px & mask) * 255) / u64::from(mask)) as u32);
            image::Luma([((77 * r + 150 * g + 29 * b) >> 8) as u8])
        });
        images.push(gray);
        remaining -= pixels;
    }
    images
}

#[cfg(windows)]
pub(super) fn capture(cancelled: &AtomicBool) -> Vec<GrayImage> {
    use std::ptr::null_mut;
    use windows_sys::Win32::{Graphics::Gdi::*, UI::WindowsAndMessaging::*};
    // Read a top-down DIB for the virtual desktop (including monitors with
    // negative coordinates). Unselect and release all GDI objects on failure.
    unsafe {
        let x = GetSystemMetrics(SM_XVIRTUALSCREEN);
        let y = GetSystemMetrics(SM_YVIRTUALSCREEN);
        let w = GetSystemMetrics(SM_CXVIRTUALSCREEN);
        let h = GetSystemMetrics(SM_CYVIRTUALSCREEN);
        if w <= 0 || h <= 0 || i64::from(w) * i64::from(h) > MAX_PIXELS as i64 {
            return Vec::new();
        }
        let source = GetDC(null_mut());
        if source.is_null() {
            return Vec::new();
        }
        let dest = CreateCompatibleDC(source);
        if dest.is_null() {
            ReleaseDC(null_mut(), source);
            return Vec::new();
        }
        let info = BITMAPINFO {
            bmiHeader: BITMAPINFOHEADER {
                biSize: size_of::<BITMAPINFOHEADER>() as u32,
                biWidth: w,
                biHeight: -h,
                biPlanes: 1,
                biBitCount: 32,
                biCompression: BI_RGB,
                ..Default::default()
            },
            ..Default::default()
        };
        let mut pixels = null_mut();
        let bitmap = CreateDIBSection(source, &info, DIB_RGB_COLORS, &mut pixels, null_mut(), 0);
        let mut images = Vec::new();
        if !bitmap.is_null() {
            let old = SelectObject(dest, bitmap);
            if !old.is_null() {
                if !pixels.is_null()
                    && !cancelled.load(Ordering::Acquire)
                    && BitBlt(dest, 0, 0, w, h, source, x, y, SRCCOPY | CAPTUREBLT) != 0
                    && GdiFlush() != 0
                {
                    let bytes =
                        std::slice::from_raw_parts(pixels.cast::<u8>(), (w * h * 4) as usize);
                    let gray = bytes
                        .as_chunks::<4>()
                        .0
                        .iter()
                        .map(|p| {
                            ((77 * u32::from(p[2]) + 150 * u32::from(p[1]) + 29 * u32::from(p[0]))
                                >> 8) as u8
                        })
                        .collect();
                    images.extend(GrayImage::from_raw(w as u32, h as u32, gray));
                }
                SelectObject(dest, old);
            }
            DeleteObject(bitmap);
        }
        DeleteDC(dest);
        ReleaseDC(null_mut(), source);
        images
    }
}
