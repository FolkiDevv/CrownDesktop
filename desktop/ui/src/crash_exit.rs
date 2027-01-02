//! An opt-in exit status for an unwind escaping the catalog UI's main
//! event loop. No panic data or additional messages enter the owner stream.
use std::panic::{self, UnwindSafe};

mod frames;

fn enabled(args: &[String], flag: Option<&str>) -> bool {
    flag == Some("1")
        && match args {
            [_, stream] => stream == "--catalog-stream",
            [_, stream, guard] => stream == "--catalog-stream" && guard == "--welcome-guard",
            _ => false,
        }
}

fn catch_main<T>(run: impl FnOnce() -> T + UnwindSafe) -> Result<T, i32> {
    panic::catch_unwind(run).map_err(|payload| {
        // A custom payload's destructor can itself panic. Leave it to
        // process teardown without displaying or inspecting its contents.
        std::mem::forget(payload);
        86
    })
}

/// Call once from main with the complete argv, before starting UI workers.
pub(crate) fn guard<T>(args: &[String], run: impl FnOnce() -> T + UnwindSafe) -> T {
    let flag = std::env::var("CROWN_UI_EXIT_REPORT").ok();
    if !enabled(args, flag.as_deref()) {
        return run();
    }
    frames::install();
    let result = catch_main(run);
    frames::finish(result.is_err());
    match result {
        Ok(value) => value,
        Err(code) => std::process::exit(code),
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn only_explicit_owner_invocations() {
        let stream = ["CrownUI", "--catalog-stream"].map(String::from);
        let welcome = ["CrownUI", "--catalog-stream", "--welcome-guard"].map(String::from);
        for flag in [
            None,
            Some(""),
            Some("0"),
            Some("true"),
            Some("1 "),
            Some("01"),
        ] {
            assert!(!enabled(&stream, flag));
            assert!(!enabled(&welcome, flag));
        }
        assert!(enabled(&stream, Some("1")));
        assert!(enabled(&welcome, Some("1")));
        for args in [
            &[][..],
            &["CrownUI"],
            &["--catalog-stream"],
            &["CrownUI", "--welcome-guard"],
            &["CrownUI", "--version"],
            &["CrownUI", "--qt-wizard"],
            &["CrownUI", "--qt-return"],
            &["CrownUI", "--welcome-guard", "--catalog-stream"],
            &["CrownUI", "--catalog-stream", "--catalog-stream"],
            &["CrownUI", "--catalog-stream", "--lang=en"],
            &["CrownUI", "--catalog-stream", "--welcome-guard", "--extra"],
        ] {
            let args: Vec<String> = args.iter().map(|arg| (*arg).to_owned()).collect();
            assert!(!enabled(&args, Some("1")));
        }
    }

    #[test]
    fn only_an_escaping_unwind_selects_the_exit_status() {
        assert_eq!(catch_main(|| Ok::<_, u8>(())), Ok(Ok(())));
        assert_eq!(catch_main(|| Err::<(), _>(86)), Ok(Err(86)));
        assert_eq!(catch_main::<()>(|| panic!("synthetic")), Err(86));
    }

    #[test]
    fn caught_worker_panic_returns_normally() {
        let result = catch_main(|| {
            std::thread::spawn(|| panic::catch_unwind(|| panic!("synthetic worker")).is_err())
                .join()
                .unwrap()
        });
        assert_eq!(result, Ok(true));
    }
}
