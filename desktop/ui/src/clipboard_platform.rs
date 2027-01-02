//! Keep Slint's selected backend and intercept only ordinary clipboard writes.
use i_slint_core::{InternalToken, SlintContextWeak};
use slint::PlatformError;
use slint::platform::{self, Clipboard, EventLoopProxy, Platform, WindowAdapter};
use std::fmt;
use std::ops::ControlFlow;
use std::rc::Rc;
use std::time::Duration;

pub(super) fn install() -> Result<(), PlatformError> {
    let backend = i_slint_backend_selector::create_backend()?;
    platform::set_platform(wrap(backend)).map_err(PlatformError::SetPlatformError)
}

pub(super) fn wrap(inner: Box<dyn Platform>) -> Box<dyn Platform> {
    Box::new(ClipboardPlatform(inner))
}

struct ClipboardPlatform(Box<dyn Platform>);

impl Platform for ClipboardPlatform {
    // Winit needs the very same context that owns this decorator. Forward
    // both hidden hooks from the pinned 1.19.1 trait, including its tokens.
    fn bind_context(&self, context: SlintContextWeak, token: InternalToken) {
        self.0.bind_context(context, token);
    }

    fn create_window_adapter(&self) -> Result<Rc<dyn WindowAdapter>, PlatformError> {
        self.0.create_window_adapter()
    }

    fn run_event_loop(&self) -> Result<(), PlatformError> {
        self.0.run_event_loop()
    }

    fn process_events(
        &self,
        timeout: Option<Duration>,
        token: InternalToken,
    ) -> Result<ControlFlow<()>, PlatformError> {
        self.0.process_events(timeout, token)
    }

    #[allow(deprecated)]
    fn set_event_loop_quit_on_last_window_closed(&self, quit: bool) {
        self.0.set_event_loop_quit_on_last_window_closed(quit);
    }

    fn new_event_loop_proxy(&self) -> Option<Box<dyn EventLoopProxy>> {
        self.0.new_event_loop_proxy()
    }

    fn duration_since_start(&self) -> Duration {
        self.0.duration_since_start()
    }

    fn click_interval(&self) -> Duration {
        self.0.click_interval()
    }

    fn cursor_flash_cycle(&self) -> Duration {
        self.0.cursor_flash_cycle()
    }

    fn set_clipboard_text(&self, text: &str, clipboard: Clipboard) {
        // Handled includes a refused sensitive write. Never retry it via
        // the backend's unprotected clipboard.
        if clipboard == Clipboard::DefaultClipboard && super::protect_manual_copy(text) {
            return;
        }
        self.0.set_clipboard_text(text, clipboard);
    }

    fn clipboard_text(&self, clipboard: Clipboard) -> Option<String> {
        self.0.clipboard_text(clipboard)
    }

    fn debug_log(&self, arguments: fmt::Arguments<'_>) {
        self.0.debug_log(arguments);
    }

    fn open_url(&self, url: &str) -> Result<(), PlatformError> {
        self.0.open_url(url)
    }
}
