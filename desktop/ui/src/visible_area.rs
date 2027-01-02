//! Fit the layout to the visible part of an oversized macOS client.
//! The native size, position, focus and minimum always remain AppKit's.
use crate::ui::{CrownWindow, WorkInsets};
use slint::ComponentHandle;
use slint::winit_030::{
    WinitWindowAccessor,
    winit::{
        event::WindowEvent,
        raw_window_handle::{HasWindowHandle, RawWindowHandle},
    },
};

#[repr(C)]
#[derive(Clone, Copy, Default)]
struct Rect {
    x: f64,
    y: f64,
    width: f64,
    height: f64,
}

unsafe extern "C" {
    fn crown_client_bounds(
        view: *mut std::ffi::c_void,
        client: *mut Rect,
        frame: *mut Rect,
        work: *mut Rect,
    ) -> bool;
}

// Input rectangles share AppKit screen coordinates in points, with Y increasing
// upwards. Fractions of the entire native view also work across scale changes.
// Never measure the reduced Slint layout here or repeated reveals would shrink it.
fn insets(client: Rect, frame: Rect, work: Rect) -> Option<WorkInsets> {
    fn axis(origin: f64, size: f64, outer: f64, start: f64, span: f64) -> Option<(f32, f32)> {
        if size <= 0.
            || outer < size
            || span <= 0.
            || ![origin, size, outer, start, span]
                .into_iter()
                .all(f64::is_finite)
        {
            return None;
        }
        // A fitting axis can simply be dragged back. Do not squash its layout
        // while the user moves the window between screens.
        if outer <= span {
            return Some((0., 0.));
        }
        let near = (start - origin).max(0.);
        let far = (origin + size - (start + span)).max(0.);
        if near + far >= size {
            return None;
        }
        Some(((near / size) as f32, (far / size) as f32))
    }
    let (left, right) = axis(client.x, client.width, frame.width, work.x, work.width)?;
    let (bottom, top) = axis(client.y, client.height, frame.height, work.y, work.height)?;
    Some(WorkInsets {
        left,
        top,
        right,
        bottom,
    })
}

pub fn refresh(window: &CrownWindow) {
    let next = window.window().with_winit_window(|native| {
        let handle = native.window_handle().ok()?;
        let RawWindowHandle::AppKit(view) = handle.as_raw() else {
            return None;
        };
        let mut client = Rect::default();
        let mut frame = Rect::default();
        let mut work = Rect::default();
        // SAFETY: the main-thread winit handle borrows a live NSView for this
        // call only. The output rectangles are writable and match the C ABI.
        if !unsafe {
            crown_client_bounds(view.ns_view.as_ptr(), &mut client, &mut frame, &mut work)
        } {
            return None;
        }
        insets(client, frame, work)
    });
    if let Some(Some(next)) = next
        && next != window.get_work_insets()
    {
        window.set_work_insets(next);
    }
}

pub fn on_event(window: &CrownWindow, event: &WindowEvent) {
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

#[cfg(test)]
mod tests {
    use super::*;

    fn rect(x: f64, y: f64, width: f64, height: f64) -> Rect {
        Rect {
            x,
            y,
            width,
            height,
        }
    }

    fn assert_edges(actual: WorkInsets, client: Rect, expected: [f64; 4]) {
        let edges = [actual.left, actual.top, actual.right, actual.bottom];
        for ((ratio, size), loss) in edges
            .into_iter()
            .zip([client.width, client.height, client.width, client.height])
            .zip(expected)
        {
            assert!((f64::from(ratio) * size - loss).abs() < 0.001);
        }
    }

    #[test]
    fn welcome_launch_resize_and_reveal_keep_the_whole_usable_client() {
        let work = rect(0., 58., 960., 632.);
        for width in [960., 680., 681., 980., 960.] {
            let client = rect(0., -22., width, 680.);
            let frame = rect(0., -22., width, 712.);
            let edges = insets(client, frame, work).unwrap();
            assert_edges(edges.clone(), client, [0., 0., (width - 960.).max(0.), 80.]);
            assert_eq!(insets(client, frame, work), Some(edges.clone()));
            assert_eq!(width as f32 * (1. - edges.right) < 681., width == 680.);
            assert_eq!(680. - 680. * edges.bottom, 600.);
        }
    }

    #[test]
    fn the_title_bar_can_overflow_even_when_the_undecorated_client_fits() {
        let client = rect(30., -12., 980., 680.);
        let frame = rect(30., -12., 980., 712.);
        assert_edges(
            insets(client, frame, rect(0., 0., 1440., 700.)).unwrap(),
            client,
            [0., 0., 0., 12.],
        );
    }

    #[test]
    fn fitting_axes_keep_user_placement_and_reset_after_a_screen_change() {
        let client = rect(-900., -22., 980., 680.);
        let frame = rect(-900., -22., 980., 712.);
        assert_edges(
            insets(client, frame, rect(0., 58., 1440., 632.)).unwrap(),
            client,
            [0., 0., 0., 80.],
        );
        assert_eq!(
            insets(client, frame, rect(0., 0., 1440., 900.)),
            Some(WorkInsets::default())
        );
        assert_eq!(insets(client, frame, frame), Some(WorkInsets::default()));
    }

    #[test]
    fn negative_screen_origins_and_scale_preserve_all_four_edges() {
        for scale in [1., 1.5, 2.] {
            let client = rect(-1250. * scale, -100. * scale, 980. * scale, 680. * scale);
            let frame = rect(client.x, client.y, client.width, 712. * scale);
            let work = rect(-1200. * scale, -80. * scale, 880. * scale, 640. * scale);
            assert_edges(
                insets(client, frame, work).unwrap(),
                rect(0., 0., 980., 680.),
                [50., 20., 50., 20.],
            );
        }
    }

    #[test]
    fn detached_or_invalid_geometry_never_collapses_the_layout() {
        let client = rect(0., 0., 980., 680.);
        let frame = rect(0., 0., 980., 712.);
        for work in [
            Rect::default(),
            rect(1000., 0., 800., 600.),
            rect(0., 0., 960., f64::NAN),
        ] {
            assert!(insets(client, frame, work).is_none());
        }
        assert!(insets(client, Rect::default(), frame).is_none());
    }
}
