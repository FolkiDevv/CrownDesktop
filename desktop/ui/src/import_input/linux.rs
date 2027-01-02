//! On Linux the renderer must distinguish an unavailable portal from a
//! deliberate Cancel. rfd returns None for both and can launch an external
//! utility. Ask the same desktop portal directly and keep the fallback local.
use super::{
    Ticket,
    input::MAX_ITEMS,
    local::{self, Mode},
};
use crate::ui::CrownWindow;
use ashpd::{
    Error, PortalError, WindowIdentifier,
    desktop::{
        ResponseError,
        file_chooser::{OpenFileRequest, SaveFileRequest, SelectedFiles},
    },
};
use slint::{
    ComponentHandle,
    winit_030::{
        WinitWindowAccessor,
        winit::raw_window_handle::{HasDisplayHandle, HasWindowHandle},
    },
};
use std::path::PathBuf;
use std::sync::atomic::Ordering;

// Invalidated on hide, Escape and owner shutdown, even if the user
// reopens the same page while a native portal is still replying.
thread_local! {
    static GENERATION: std::cell::Cell<u64> = const { std::cell::Cell::new(0) };
}

pub(super) fn invalidate() {
    GENERATION.set(GENERATION.get().wrapping_add(1));
}

type Choice = Result<Option<Vec<PathBuf>>, ()>;

// ashpd separates the result of sending the request from the terminal
// Response signal. A completed interaction can end without a selection
// (1 = Cancelled, 2 = Other, e.g. dialog dismissal). Never reopen a chooser.
fn completed(mode: Mode, result: Result<SelectedFiles, Error>) -> Choice {
    match result {
        Ok(files) => paths(files.uris(), matches!(mode, Mode::Open)),
        Err(Error::Response(ResponseError::Cancelled | ResponseError::Other)) => Ok(None),
        Err(_) => Err(()),
    }
}

// Only a missing FileChooser service/interface can offer the in-app
// alternative. A timeout, denial or ambiguous failure must stay terminal.
fn portal_error(error: Error) -> Option<Choice> {
    use zbus::fdo::Error as BusError;
    match error {
        Error::Response(ResponseError::Cancelled)
        | Error::Portal(PortalError::Cancelled(_) | PortalError::WindowDestroyed(_)) => {
            Some(Ok(None))
        }
        Error::PortalNotFound(interface)
            if interface.as_str() == "org.freedesktop.portal.FileChooser" =>
        {
            None
        }
        // ashpd wraps method errors in PortalError and proxy errors in Zbus.
        Error::Portal(PortalError::ZBus(error)) | Error::Zbus(error) => {
            match BusError::from(error) {
                BusError::ServiceUnknown(_)
                | BusError::UnknownInterface(_)
                | BusError::UnknownMethod(_) => None,
                _ => Some(Err(())),
            }
        }
        _ => Some(Err(())),
    }
}

fn paths(uris: &[ashpd::url::Url], multiple: bool) -> Choice {
    if uris.is_empty() || (!multiple && uris.len() != 1) {
        return Err(());
    }
    // Preserve the overflow entry so input::files rejects oversized batches.
    uris.iter()
        .take(MAX_ITEMS + 1)
        .map(|uri| {
            if uri.scheme() != "file"
                || uri.host().is_some()
                || uri.query().is_some()
                || uri.fragment().is_some()
            {
                return Err(());
            }
            let path = uri.to_file_path().map_err(|_| ())?;
            local::local_path(&path).then_some(path).ok_or(())
        })
        .collect::<Result<Vec<_>, _>>()
        .map(Some)
}

async fn pick(
    window: &CrownWindow,
    title: &'static str,
    mode: Mode,
    ticket: Option<&Ticket>,
) -> Choice {
    let generation = GENERATION.get();
    let page = window.get_page();
    let active = || {
        GENERATION.get() == generation
            && window.get_window_shown()
            && window.get_page() == page
            && window.get_step() == 0
            && window.get_s().pending.is_empty()
            && ticket
                .is_none_or(|t| !t.load(Ordering::Acquire) && crate::client::can_import(window))
    };
    if !active() {
        return Ok(None);
    }
    let raw = window
        .window()
        .with_winit_window(|native| {
            Some((
                native.window_handle().ok()?.as_raw(),
                native.display_handle().ok()?.as_raw(),
            ))
        })
        .flatten()
        .ok_or(())?;
    let parent = WindowIdentifier::from_raw_handle(&raw.0, Some(&raw.1)).await;
    if !active() {
        return Ok(None);
    }
    let multiple = matches!(mode, Mode::Open);
    let response = match mode {
        Mode::Save(name) => {
            let extension = name.rsplit_once('.').ok_or(())?.1;
            let filter = ashpd::desktop::file_chooser::FileFilter::new(extension)
                .glob(&format!("*.{extension}"));
            SaveFileRequest::default()
                .identifier(parent)
                .title(title)
                .current_name(name)
                .filter(filter)
                .modal(true)
                .send()
                .await
        }
        _ => {
            OpenFileRequest::default()
                .identifier(parent)
                .title(title)
                .multiple(multiple)
                .modal(true)
                .send()
                .await
        }
    };
    if !active() {
        return Ok(None);
    }
    match response {
        Ok(request) => completed(mode, request.response()),
        Err(error) => {
            if let Some(result) = portal_error(error) {
                return result;
            }
            if ashpd::is_sandboxed().await {
                return Err(());
            }
            if !active() {
                return Ok(None);
            }
            local::choose(window, title, mode, active).await
        }
    }
}

pub(super) async fn open(window: &CrownWindow, title: &'static str, ticket: &Ticket) -> Choice {
    pick(window, title, Mode::Open, Some(ticket)).await
}

pub(crate) async fn program_path(
    window: &CrownWindow,
    title: &'static str,
) -> Result<Option<PathBuf>, ()> {
    Ok(pick(window, title, Mode::Program, None)
        .await?
        .and_then(|mut paths| paths.pop()))
}

pub(crate) async fn save_path(
    window: &CrownWindow,
    title: &'static str,
    name: &'static str,
) -> Result<Option<PathBuf>, ()> {
    Ok(pick(window, title, Mode::Save(name), None)
        .await?
        .and_then(|mut paths| paths.pop()))
}

#[cfg(test)]
mod tests {
    use super::*;
    use ashpd::url::Url;
    // Exercise the pinned ashpd decoder with a synthetic (ua{sv}) signal.
    // No session bus, UI, filesystem or clipboard is needed.
    fn signal(code: u32, uris: &[&str]) -> Result<SelectedFiles, Error> {
        use ashpd::desktop::Response;
        use std::collections::HashMap;
        let mut fields = HashMap::new();
        if !uris.is_empty() {
            fields.insert("uris", zbus::zvariant::Value::new(uris.to_vec()));
        }
        let message = zbus::Message::signal(
            "/org/freedesktop/portal/desktop/request/test",
            "org.freedesktop.portal.Request",
            "Response",
        )
        .unwrap()
        .build(&(code, fields))
        .unwrap();
        match message.body().deserialize::<Response<SelectedFiles>>()? {
            Response::Ok(files) => Ok(files),
            Response::Err(status) => Err(status.into()),
        }
    }

    #[test]
    fn cancelled_and_dismissed_dialogs_are_silent_for_all_consumers() {
        for mode in [
            Mode::Open,
            Mode::Program,
            Mode::Save("Crown.log"),
            Mode::Save("Crown-report.txt"),
        ] {
            for code in [1, 2] {
                assert_eq!(completed(mode, signal(code, &[])), Ok(None));
            }
            assert_eq!(completed(mode, signal(0, &[])), Err(()));
            assert_eq!(completed(mode, signal(3, &[])), Err(()));
            assert_eq!(completed(mode, Err(Error::NoResponse)), Err(()));
        }
    }

    #[test]
    fn file_and_qr_can_open_together_but_program_and_save_are_single() {
        let files = ["file:///tmp/config.conf", "file:///tmp/qr.png"];
        assert_eq!(
            completed(Mode::Open, signal(0, &files)),
            Ok(Some(vec![
                PathBuf::from("/tmp/config.conf"),
                PathBuf::from("/tmp/qr.png")
            ]))
        );
        for mode in [
            Mode::Program,
            Mode::Save("Crown.log"),
            Mode::Save("Crown-report.txt"),
        ] {
            assert!(completed(mode, signal(0, &files)).is_err());
            assert_eq!(
                completed(mode, signal(0, &files[..1])),
                Ok(Some(vec![PathBuf::from("/tmp/config.conf")]))
            );
        }
    }

    #[test]
    fn only_a_missing_backend_should_offer_the_local_picker() {
        use zbus::fdo::Error as BusError;
        let interface = "org.freedesktop.portal.FileChooser".try_into().unwrap();
        assert!(portal_error(Error::PortalNotFound(interface)).is_none());
        for error in [
            BusError::ServiceUnknown(String::new()),
            BusError::UnknownMethod(String::new()),
            BusError::UnknownInterface(String::new()),
        ] {
            assert!(portal_error(Error::Portal(PortalError::ZBus(error.clone().into()))).is_none());
            assert!(portal_error(error.into()).is_none());
        }
        for error in [
            Error::Response(ResponseError::Cancelled),
            Error::Portal(PortalError::Cancelled(String::new())),
            Error::Portal(PortalError::WindowDestroyed(String::new())),
        ] {
            assert_eq!(portal_error(error), Some(Ok(None)));
        }
        for error in [
            Error::Portal(PortalError::NotAllowed(String::new())),
            Error::Portal(PortalError::Failed(String::new())),
            Error::Response(ResponseError::Other),
            Error::NoResponse,
            Error::IO(std::io::ErrorKind::NotFound.into()),
            BusError::AccessDenied(String::new()).into(),
            BusError::NoReply(String::new()).into(),
            Error::Portal(PortalError::ZBus(
                BusError::Disconnected(String::new()).into(),
            )),
        ] {
            assert_eq!(portal_error(error), Some(Err(())));
        }
    }

    #[test]
    fn portal_results_are_local_bounded_and_unambiguous() {
        let one = Url::parse("file:///tmp/example%20file").unwrap();
        assert_eq!(
            paths(std::slice::from_ref(&one), false),
            Ok(Some(vec![PathBuf::from("/tmp/example file")]))
        );
        for uri in [
            "https://example.invalid/a",
            "file://example.invalid/a",
            "file:///tmp/x?query",
            "file:///tmp/%00",
        ] {
            assert!(paths(&[one.clone(), Url::parse(uri).unwrap()], true).is_err());
        }
        assert!(paths(&[], true).is_err());
        assert!(paths(&[one.clone(), one.clone()], false).is_err());
        assert_eq!(
            paths(&vec![one; MAX_ITEMS + 10], true)
                .unwrap()
                .unwrap()
                .len(),
            MAX_ITEMS + 1
        );
    }
}
