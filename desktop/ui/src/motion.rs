//! Mirror the desktop preference for custom animations outside Slint's animate blocks.
use crate::ui::{CrownWindow, GameBridge};
use slint::ComponentHandle;

fn apply(window: &CrownWindow, reduced: bool) {
    let game = window.global::<GameBridge>();
    if reduced != game.get_reduced() {
        game.invoke_motion(reduced);
    }
}

#[cfg(target_os = "windows")]
pub fn refresh(window: &CrownWindow) {
    use windows_sys::Win32::UI::WindowsAndMessaging::{
        SPI_GETCLIENTAREAANIMATION, SystemParametersInfoW,
    };
    let mut enabled = 0i32;
    // SAFETY: this read-only query writes one Win32 BOOL. Keep the last value on error.
    if unsafe {
        SystemParametersInfoW(
            SPI_GETCLIENTAREAANIMATION,
            0,
            (&mut enabled as *mut i32).cast(),
            0,
        )
    } != 0
    {
        apply(window, enabled == 0);
    }
}

#[cfg(target_os = "macos")]
pub fn refresh(window: &CrownWindow) {
    unsafe extern "C" {
        fn crown_reduce_motion() -> bool;
    }
    // SAFETY: AppKit is queried synchronously on the main UI thread.
    apply(window, unsafe { crown_reduce_motion() });
}

#[cfg(target_os = "linux")]
pub fn watch(window: &CrownWindow) {
    use ashpd::desktop::settings::Settings;
    use futures_lite::{StreamExt, future};
    const GROUP: &str = "org.freedesktop.appearance";
    const KEY: &str = "reduced-motion";

    // Subscribe before reading. Re-read on a signal so an older queued value cannot
    // replace a newer snapshot. A missing portal must never delay opening the UI.
    let weak = window.as_weak();
    let _ = std::thread::Builder::new()
        .name("crown-ui-motion".into())
        .spawn(move || {
            future::block_on(async {
                let Ok(settings) = Settings::new().await else {
                    return;
                };
                let mut changes = settings
                    .receive_setting_changed_with_args::<u32>(GROUP, KEY)
                    .await
                    .ok();
                loop {
                    if let Ok(value @ 0..=1) = settings.read::<u32>(GROUP, KEY).await
                        && weak
                            .upgrade_in_event_loop(move |window| apply(&window, value == 1))
                            .is_err()
                    {
                        break;
                    }
                    let Some(stream) = changes.as_mut() else {
                        break;
                    };
                    if stream.next().await.is_none() {
                        break;
                    }
                }
            });
        });
}
