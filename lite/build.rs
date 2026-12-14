fn main() {
    println!("cargo:rerun-if-changed=../desktop/history.h");
    println!("cargo:rerun-if-changed=../desktop/windows/tray.c");
    println!("cargo:rerun-if-changed=../desktop/windows/panel.h");
    println!("cargo:rerun-if-changed=../desktop/windows/history.h");
    if std::env::var_os("CARGO_FEATURE_TRAY").is_some() {
        let mut cc = cc::Build::new();
        cc.file("../desktop/windows/tray.c");
        if cc.get_compiler().is_like_msvc() {
            cc.flag("/utf-8").flag("/std:c11");
        }
        cc.compile("pajama_tray");
        println!("cargo:rerun-if-changed=../desktop/windows/bridge.ico");
        println!("cargo:rerun-if-changed=../desktop/windows/bridge.rc");
        let out = std::path::PathBuf::from(std::env::var_os("OUT_DIR").unwrap());
        let rc = "../desktop/windows/bridge.rc";
        let res = if cc.get_compiler().is_like_msvc() {
            let path = out.join("bridge.res");
            let mut cmd = cc::windows_registry::find(&std::env::var("TARGET").unwrap(), "rc.exe")
                .unwrap_or_else(|| std::process::Command::new("rc.exe"));
            assert!(
                cmd.arg("/nologo")
                    .arg("/fo")
                    .arg(&path)
                    .arg(rc)
                    .status()
                    .unwrap()
                    .success()
            );
            path
        } else {
            let path = out.join("bridge.o");
            assert!(
                std::process::Command::new("x86_64-w64-mingw32-windres")
                    .args(["-i", rc, "-O", "coff", "-o"])
                    .arg(&path)
                    .status()
                    .unwrap()
                    .success()
            );
            path
        };
        println!("cargo:rustc-link-arg={}", res.display());
        for lib in ["user32", "shell32", "gdi32", "comdlg32"] {
            println!("cargo:rustc-link-lib={lib}")
        }
    }
}
