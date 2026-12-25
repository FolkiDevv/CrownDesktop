fn main() {
    #[cfg(target_os = "macos")]
    if std::env::var("CARGO_CFG_TARGET_OS").as_deref() == Ok("macos") {
        println!("cargo:rerun-if-changed=src/reopen.m");
        println!("cargo:rustc-link-lib=framework=Foundation");
        cc::Build::new()
            .file("src/reopen.m")
            .flag("-fobjc-arc")
            .compile("lab_reopen");
    }
}
