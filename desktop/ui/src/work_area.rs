//! Keep the decorated Windows frame in the work area on show.
//! The client minimum comes from CrownWindow in logical pixels.
fn physical_minimum(edge: f32, scale: f32) -> u32 {
    (edge * scale).ceil() as u32
}

// Measurements and the minimum are all in physical pixels on this monitor.
fn fit_axis(
    origin: i32,
    inner: u32,
    outer: u32,
    start: i32,
    end: i32,
    minimum: u32,
) -> Option<(i32, u32)> {
    let area = end.checked_sub(start)?;
    if area <= 0 || inner == 0 || minimum == 0 {
        return None;
    }
    let frame = outer.checked_sub(inner)?;
    let available = (area as u32).saturating_sub(frame);
    let size = inner.min(available).max(minimum);
    // When the minimum frame cannot fit, let the far edge overflow.
    // In particular, keep the title bar at the top of the work area.
    let travel = available.saturating_sub(size);
    Some((origin.clamp(start, start + travel as i32), size))
}

// Clip only axes where even the decorated minimum cannot fit. A fitting
// window may be dragged partly off screen without moving its controls.
// The origin and extent are those of the full native client in screen pixels.
fn clipped_axis(
    origin: i32,
    inner: u32,
    outer: u32,
    start: i32,
    end: i32,
    minimum: u32,
) -> (f32, f32) {
    let span = i64::from(end) - i64::from(start);
    let frame = i64::from(outer) - i64::from(inner);
    if span <= 0 || frame < 0 || minimum == 0 || inner == 0 || i64::from(minimum) + frame <= span {
        return (0., 0.);
    }
    let size = i64::from(inner);
    let near = (i64::from(start) - i64::from(origin)).max(0);
    let far = (i64::from(origin) + size - i64::from(end)).max(0);
    if near + far >= size {
        return (0., 0.);
    }
    let ratios = (near as f32 / inner as f32, far as f32 / inner as f32);
    if ratios.0 + ratios.1 >= 1. {
        return (0., 0.);
    }
    ratios
}

#[cfg(target_os = "windows")]
fn work_rect(
    native: &slint::winit_030::winit::window::Window,
) -> Option<windows_sys::Win32::Foundation::RECT> {
    use slint::winit_030::winit::raw_window_handle::{HasWindowHandle, RawWindowHandle};
    use windows_sys::Win32::Graphics::Gdi::{
        GetMonitorInfoW, MONITOR_DEFAULTTONEAREST, MONITORINFO, MonitorFromWindow,
    };

    // An iconic window can report a placeholder position far off screen.
    if native.is_maximized() || native.fullscreen().is_some() || native.is_minimized() == Some(true)
    {
        return None;
    }
    let handle = native.window_handle().ok()?;
    let RawWindowHandle::Win32(handle) = handle.as_raw() else {
        return None;
    };
    let mut info = MONITORINFO {
        cbSize: std::mem::size_of::<MONITORINFO>() as u32,
        ..Default::default()
    };
    // SAFETY: Winit owns the live HWND for this callback. The struct
    // is initialized, writable, and used only on a successful query.
    unsafe {
        let monitor = MonitorFromWindow(handle.hwnd.get() as _, MONITOR_DEFAULTTONEAREST);
        if monitor.is_null() || GetMonitorInfoW(monitor, &mut info) == 0 {
            return None;
        }
    }
    Some(info.rcWork)
}

#[cfg(target_os = "windows")]
fn refresh(window: &crate::ui::CrownWindow) {
    use crate::ui::WorkInsets;
    use slint::{ComponentHandle, winit_030::WinitWindowAccessor};

    let next = window.window().with_winit_window(|native| {
        let work = work_rect(native)?;
        let pos = native.inner_position().ok()?;
        let outer = native.outer_size();
        let inner = native.inner_size();
        let minimum = physical_minimum(
            window.get_minimum_client_edge(),
            window.window().scale_factor(),
        );
        let (left, right) = clipped_axis(
            pos.x,
            inner.width,
            outer.width,
            work.left,
            work.right,
            minimum,
        );
        let (top, bottom) = clipped_axis(
            pos.y,
            inner.height,
            outer.height,
            work.top,
            work.bottom,
            minimum,
        );
        Some(WorkInsets {
            left,
            top,
            right,
            bottom,
        })
    });
    let next = next.flatten().unwrap_or_default();
    if next != window.get_work_insets() {
        window.set_work_insets(next);
    }
}

#[cfg(target_os = "windows")]
pub fn on_event(
    window: &crate::ui::CrownWindow,
    event: &slint::winit_030::winit::event::WindowEvent,
) {
    use slint::winit_030::winit::event::WindowEvent;
    if matches!(
        event,
        WindowEvent::Moved(_)
            | WindowEvent::Resized(_)
            | WindowEvent::ScaleFactorChanged { .. }
            | WindowEvent::Occluded(false)
            | WindowEvent::Focused(true)
            | WindowEvent::RedrawRequested
    ) {
        refresh(window);
    }
}

#[cfg(target_os = "windows")]
pub fn place(window: &crate::ui::CrownWindow) {
    use slint::ComponentHandle;
    use slint::winit_030::{
        WinitWindowAccessor,
        winit::dpi::{PhysicalPosition, PhysicalSize},
    };

    window.window().with_winit_window(|native| {
        let Some(work) = work_rect(native) else {
            return;
        };
        let Ok(pos) = native.outer_position() else {
            return;
        };
        let outer = native.outer_size();
        let inner = native.inner_size();
        let minimum = physical_minimum(
            window.get_minimum_client_edge(),
            window.window().scale_factor(),
        );
        let Some((x, width)) = fit_axis(
            pos.x,
            inner.width,
            outer.width,
            work.left,
            work.right,
            minimum,
        ) else {
            return;
        };
        let Some((y, height)) = fit_axis(
            pos.y,
            inner.height,
            outer.height,
            work.top,
            work.bottom,
            minimum,
        ) else {
            return;
        };
        if (width, height) != (inner.width, inner.height) {
            let _ = native.request_inner_size(PhysicalSize::new(width, height));
        }
        if (x, y) != (pos.x, pos.y) {
            native.set_outer_position(PhysicalPosition::new(x, y));
        }
    });
    refresh(window);
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn fitting_default_and_minimum_keep_their_client_size() {
        // The default 980 × 680 client fits after moving up past the taskbar.
        assert_eq!(fit_axis(120, 980, 996, 0, 1280, 680), Some((120, 980)));
        assert_eq!(fit_axis(52, 680, 719, 0, 752, 680), Some((33, 680)));
        for width in [680, 681] {
            assert_eq!(
                fit_axis(120, width, width + 16, 0, 1280, 680),
                Some((120, width))
            );
        }
        // A narrower work area still has space above the minimum.
        assert_eq!(fit_axis(120, 980, 996, 40, 856, 680), Some((40, 800)));
    }

    #[test]
    fn minimum_accounts_for_dpi_and_rounds_fractional_pixels_up() {
        assert_eq!(physical_minimum(680., 1.), 680);
        assert_eq!(physical_minimum(680., 1.25), 850);
        assert_eq!(physical_minimum(680., 1.5), 1020);
        assert_eq!(physical_minimum(680., 1.0625), 723);
        assert_eq!(physical_minimum(680., 2.), 1360);
    }

    #[test]
    fn undersized_work_area_keeps_title_bar_and_scaled_minimum_on_reveal() {
        let minimum = physical_minimum(680., 1.5);
        // 960 physical pixels cannot hold a 1020 px client and 60 px frame.
        for height in [900, 1020, 1200] {
            let frame = fit_axis(-1050, height, height + 60, 48, 1008, minimum).unwrap();
            assert_eq!(frame, (48, 1020));
            assert_eq!(
                fit_axis(frame.0, frame.1, frame.1 + 60, 48, 1008, minimum),
                Some(frame)
            );
        }
        assert_eq!(fit_axis(50, 980, 996, -600, 0, 680), Some((-600, 680)));
    }

    #[test]
    fn tray_restore_moves_only_the_overhanging_axis_and_is_idempotent() {
        // A second display to the left, with a dock at the left edge.
        assert_eq!(
            fit_axis(-1900, 1470, 1494, -1848, 0, 1020),
            Some((-1848, 1470))
        );
        assert_eq!(
            fit_axis(-1500, 1470, 1494, -1848, 0, 1020),
            Some((-1500, 1470))
        );
        let y = fit_axis(56, 680, 719, 0, 752, 680).unwrap();
        assert_eq!(y, (33, 680));
        assert_eq!(fit_axis(y.0, y.1, y.1 + 39, 0, 752, 680), Some(y));
        // A subsequent reveal must respect a valid user move.
        assert_eq!(fit_axis(18, 680, 719, 0, 752, 680), Some((18, 680)));
    }

    #[test]
    fn incomplete_native_measurements_do_not_resize_the_client() {
        assert_eq!(fit_axis(80, 680, 0, 0, 752, 680), None);
        assert_eq!(fit_axis(80, 680, 640, 0, 752, 680), None);
        assert_eq!(fit_axis(80, 0, 39, 0, 752, 680), None);
        assert_eq!(fit_axis(112, 680, 720, 0, 0, 680), None);
        assert_eq!(fit_axis(112, 680, 720, 0, 752, 0), None);
    }

    #[test]
    fn small_work_area_uses_the_visible_client_after_placement() {
        // At 125%, 1366 x 768 with a 48 px bottom taskbar. The top 39 px
        // and bottom 10 px of the decorated window are outside its client.
        let min = physical_minimum(680., 1.25);
        let (y, height) = fit_axis(100, 850, 899, 0, 720, min).unwrap();
        assert_eq!((y, height), (0, 850));
        let insets = clipped_axis(y + 39, height, height + 49, 0, 720, min);
        assert_eq!(insets, (0., 169. / 850.));
        assert_eq!(height as f32 * (1. - insets.1), 681.);
        assert_eq!(clipped_axis(39, 850, 899, 0, 720, min), insets);
        // Restore on a second monitor, where the minimum fits even if the
        // current position temporarily extends beyond the work area.
        assert_eq!(clipped_axis(-75, 850, 899, -20, 879, min), (0., 0.));
    }

    #[test]
    fn clipping_is_relative_to_the_full_client_on_each_axis() {
        assert_eq!(
            clipped_axis(-1080, 1020, 1044, -1024, -124, 1020),
            (56. / 1020., 64. / 1020.)
        );
        assert_eq!(clipped_axis(10, 851, 871, 0, 1366, 850), (0., 0.));
        assert_eq!(clipped_axis(10, 852, 872, 0, 1366, 850), (0., 0.));
        for (origin, size, outer, start, end, min) in [
            (0, 680, 679, 0, 600, 680),
            (0, 0, 16, 0, 600, 680),
            (0, 680, 720, 5, 5, 680),
            (0, 680, 720, 0, 600, 0),
            (i32::MIN, 680, 720, 0, 600, 680),
            (i32::MAX, u32::MAX, u32::MAX, 0, 600, 680),
            (0, u32::MAX, u32::MAX, 0, 1, u32::MAX),
        ] {
            assert_eq!(clipped_axis(origin, size, outer, start, end, min), (0., 0.));
        }
    }
}
