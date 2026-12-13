fn main() {
    println!("cargo:rerun-if-changed=../desktop/windows/tray.c");
    if std::env::var_os("CARGO_FEATURE_TRAY").is_some() {
        let mut cc = cc::Build::new();
        cc.file("../desktop/windows/tray.c");
        if cc.get_compiler().is_like_msvc() {
            cc.flag("/utf-8");
        }
        cc.compile("pajama_tray");
        for lib in ["user32", "shell32", "gdi32", "comdlg32"] {
            println!("cargo:rustc-link-lib={lib}")
        }
    }
}
