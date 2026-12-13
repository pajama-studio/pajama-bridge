use super::*;
#[cfg(unix)]
pub fn directory(path: &Path, create: bool) -> R<()> {
    use std::os::unix::fs::{DirBuilderExt, MetadataExt};
    if create {
        fs::DirBuilder::new()
            .mode(0o700)
            .create(path)
            .map_err(exists)?;
    }
    let info = path.symlink_metadata().code("not_configured")?;
    if !info.is_dir() || info.mode() & 0o077 != 0 || info.uid() != unsafe { libc::geteuid() } {
        return Err("insecure_home");
    }
    Ok(())
}
fn exists(e: io::Error) -> &'static str {
    if e.kind() == io::ErrorKind::AlreadyExists {
        "already_configured"
    } else {
        "storage_error"
    }
}

#[cfg(windows)]
pub fn directory(path: &Path, create: bool) -> R<()> {
    use std::{ffi::c_void, os::windows::ffi::OsStrExt, ptr::null_mut};
    use windows_sys::Win32::{
        Foundation::{CloseHandle, LocalFree},
        Security::{Authorization::*, *},
        Storage::FileSystem::CreateDirectoryW,
        System::Threading::{GetCurrentProcess, OpenProcessToken},
    };
    struct Local(*mut c_void);
    impl Drop for Local {
        fn drop(&mut self) {
            unsafe {
                LocalFree(self.0);
            }
        }
    }
    const DENY: &str = "insecure_home";
    // Compare the protected, inheritable user+SYSTEM DACL with the canonical
    // descriptor produced by Windows. All API-owned pointers are freed by Local.
    fn canonical(sd: PSECURITY_DESCRIPTOR) -> R<Vec<u16>> {
        unsafe {
            let mut text = null_mut();
            let mut len = 0;
            if ConvertSecurityDescriptorToStringSecurityDescriptorW(
                sd,
                1,
                DACL_SECURITY_INFORMATION,
                &mut text,
                &mut len,
            ) == 0
            {
                return Err(DENY);
            }
            let _owned = Local(text.cast());
            Ok(std::slice::from_raw_parts(text, len as usize).to_vec())
        }
    }
    let name: Vec<_> = path.as_os_str().encode_wide().chain([0]).collect();
    unsafe {
        let mut t = null_mut();
        if OpenProcessToken(GetCurrentProcess(), TOKEN_QUERY, &mut t) == 0 {
            return Err(DENY);
        }
        let mut info = [0u64; 64];
        let mut len = 0;
        let ok = GetTokenInformation(
            t,
            TokenUser,
            info.as_mut_ptr().cast(),
            size_of_val(&info) as u32,
            &mut len,
        );
        CloseHandle(t);
        if ok == 0 {
            return Err(DENY);
        }
        let user = &*info.as_ptr().cast::<TOKEN_USER>();
        let mut sid = null_mut();
        if ConvertSidToStringSidW(user.User.Sid, &mut sid) == 0 {
            return Err(DENY);
        }
        let _sid = Local(sid.cast());
        let mut n = 0;
        while *sid.add(n) != 0 {
            n += 1
        }
        let account = String::from_utf16(std::slice::from_raw_parts(sid, n)).code(DENY)?;
        let sddl: Vec<_> = format!("D:P(A;OICI;FA;;;{account})(A;OICI;FA;;;SY)\0")
            .encode_utf16()
            .collect();
        let mut sd = Local(null_mut());
        if ConvertStringSecurityDescriptorToSecurityDescriptorW(
            sddl.as_ptr(),
            1,
            &mut sd.0,
            null_mut(),
        ) == 0
        {
            return Err(DENY);
        }
        if create {
            let sa = SECURITY_ATTRIBUTES {
                nLength: size_of::<SECURITY_ATTRIBUTES>() as u32,
                lpSecurityDescriptor: sd.0,
                bInheritHandle: 0,
            };
            if CreateDirectoryW(name.as_ptr(), &sa) == 0 {
                return Err(exists(io::Error::last_os_error()));
            }
        }
        if !path.symlink_metadata().code("not_configured")?.is_dir() {
            return Err(DENY);
        }
        let mut actual = Local(null_mut());
        if GetNamedSecurityInfoW(
            name.as_ptr(),
            SE_FILE_OBJECT,
            DACL_SECURITY_INFORMATION,
            null_mut(),
            null_mut(),
            null_mut(),
            null_mut(),
            &mut actual.0,
        ) != 0
            || canonical(actual.0)? != canonical(sd.0)?
        {
            return Err(DENY);
        }
    }
    Ok(())
}

pub fn home() -> R<PathBuf> {
    let base = if let Some(p) = std::env::var_os("PAJAMA_BRIDGE_HOME") {
        PathBuf::from(p)
    } else {
        #[cfg(windows)]
        let path = PathBuf::from(std::env::var_os("LOCALAPPDATA").ok_or("missing_localappdata")?);
        #[cfg(unix)]
        let path = PathBuf::from(std::env::var_os("HOME").ok_or("missing_home")?)
            .join("Library/Application Support");
        path.join("PajamaBridge")
    };
    if !base.is_absolute() {
        return Err("home_must_be_absolute");
    }
    Ok(base.join("v1"))
}

pub fn read(dir: &Path) -> R<Value> {
    directory(dir, false)?;
    let raw = fs::read(dir.join("identity.json")).code("invalid_config")?;
    let v: Value = serde_json::from_slice(&raw).code("invalid_config")?;
    if !valid_name(field(&v, "Name")?) || !digest(field(&v, "Token")?) || !digest(field(&v, "Pin")?)
    {
        return Err("invalid_config");
    }
    net::addr(field(&v, "Address")?)?;
    Ok(v)
}

pub fn pair(dir: &Path) -> R<Value> {
    let input = if io::stdin().is_terminal() {
        rpassword::prompt_password("Invitation (hidden): ").code("invalid_invite")?
    } else {
        let mut s = String::new();
        io::stdin()
            .take(512)
            .read_to_string(&mut s)
            .code("invalid_invite")?;
        s
    };
    enroll(dir, &input)
}
pub fn enroll(dir: &Path, input: &str) -> R<Value> {
    let p: Vec<_> = input.trim().split('/').collect();
    if input.len() >= 512
        || p.len() != 5
        || p[0] != "pb1"
        || net::addr(p[1]).is_err()
        || !valid_name(p[2])
        || !digest(p[3])
        || !digest(p[4])
    {
        return Err("invalid_invite");
    }
    let v = json!({"Address":p[1],"Name":p[2],"Pin":p[3],"Token":secret()?});
    fs::create_dir_all(dir.parent().ok_or("invalid_config")?).code(IO)?;
    directory(dir, true)?;
    let setup = (|| {
        let mut f = create(&dir.join("identity.json"))?;
        f.write_all(v.to_string().as_bytes()).code(IO)?;
        f.sync_all().code(IO)?;
        drop(f);
        let reply = net::call(&v, "pair", &json!({"secret":p[4]}))?;
        if reply["name"] != v["Name"] {
            return Err("bad_response");
        }
        Ok(v)
    })();
    if setup.is_err() {
        let _ = fs::remove_file(dir.join("identity.json"));
        let _ = fs::remove_dir(dir);
    }
    setup
}
