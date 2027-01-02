//! Input is queued to Go. A displayed frame can predate the latest press.
//! Only a new user press may lift a local pause, never a delayed frame.
#[derive(Default)]
pub(super) enum Activity {
    #[default]
    Idle,
    Started,
    Suspended,
}

impl Activity {
    pub(super) fn accept(&mut self, action: &str, active: bool, running: bool) -> bool {
        match action {
            "pause" => {
                let send = match self {
                    Self::Started => true,
                    Self::Idle => running,
                    Self::Suspended => false,
                };
                *self = Self::Suspended;
                send
            }
            "press" | "reset" | "mute" | "volume" | "sample" if !active => false,
            "press" => {
                *self = Self::Started;
                true
            }
            "reset" => {
                *self = Self::Idle;
                true
            }
            _ => true,
        }
    }

    pub(super) fn can_advance(&self, active: bool) -> bool {
        active && !matches!(self, Self::Suspended)
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn loss_before_running_frame_still_pauses() {
        for running in [false, true] {
            let mut input = Activity::default();
            assert!(input.accept("press", true, false));
            assert!(input.accept("release", true, false));
            // Tab away, a modal, or a blur before Go reports the new run.
            assert!(input.accept("pause", false, running));
            assert!(!input.accept("pause", false, true));
            assert!(!input.can_advance(false));
            // A late running frame or window reveal cannot restart the clock.
            assert!(!input.can_advance(true));
            assert!(input.accept("release", false, true));
            assert!(input.accept("show", true, false));
            assert!(input.accept("mute", true, false));
            assert!(!input.can_advance(true));
            assert!(input.accept("press", true, false));
            assert!(input.can_advance(true));
        }
    }

    #[test]
    fn suspended_frames_stay_quiet_until_an_explicit_restart() {
        let mut input = Activity::default();
        for _ in 0..3 {
            assert!(input.accept("press", true, false));
            assert!(input.can_advance(true));
            assert!(input.accept("pause", false, true));
            for active in [false, true, false, true] {
                for running in [true, false] {
                    assert!(!input.accept("pause", active, running));
                    assert!(input.accept("release", active, running));
                    assert!(!input.can_advance(active));
                }
            }
        }
    }

    #[test]
    fn inactive_controls_cannot_change_a_run_or_preferences() {
        let mut input = Activity::default();
        assert!(!input.accept("pause", false, false));
        for action in ["press", "reset", "mute", "volume", "sample"] {
            assert!(!input.accept(action, false, false));
        }
        assert!(!input.can_advance(true));
        assert!(input.accept("press", true, false));
        assert!(!input.can_advance(false));
        assert!(input.accept("release", true, true));
        assert!(input.can_advance(true));
        assert!(input.accept("pause", true, true));
        assert!(input.accept("reset", true, false));
        assert!(!input.accept("pause", true, false));
    }
}
