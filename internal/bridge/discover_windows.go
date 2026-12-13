package bridge

import (
	"os"
	"path/filepath"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

func localApplications(provider string) []string {
	names := []string{"Codex", "ChatGPT"}
	if provider == "antigravity" {
		names = []string{"Antigravity", "Antigravity IDE"}
	}
	var paths []string
	for _, name := range names {
		for _, root := range []registry.Key{registry.CURRENT_USER, registry.LOCAL_MACHINE} {
			key, err := registry.OpenKey(root, "Software\\Microsoft\\Windows\\CurrentVersion\\App Paths\\"+name+".exe", registry.QUERY_VALUE)
			if err != nil {
				continue
			}
			path, _, _ := key.GetStringValue("")
			key.Close()
			paths = append(paths, path)
		}
		for _, base := range []string{os.Getenv("ProgramFiles"), filepath.Join(os.Getenv("LOCALAPPDATA"), "Programs")} {
			paths = append(paths, filepath.Join(base, name, name+".exe"))
		}
	}
	return paths
}

func appRunning(path string) (bool, error) {
	var current uint32
	if err := windows.ProcessIdToSessionId(windows.GetCurrentProcessId(), &current); err != nil {
		return false, err
	}
	h, e := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if e != nil {
		return false, e
	}
	defer windows.CloseHandle(h)
	var p windows.ProcessEntry32
	p.Size = uint32(unsafe.Sizeof(p))
	for e = windows.Process32First(h, &p); e == nil; e = windows.Process32Next(h, &p) {
		if !strings.EqualFold(windows.UTF16ToString(p.ExeFile[:]), filepath.Base(path)) {
			continue
		}
		var session uint32
		if err := windows.ProcessIdToSessionId(p.ProcessID, &session); err != nil || session != current {
			continue
		}
		proc, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, p.ProcessID)
		if err != nil {
			return false, err
		}
		size := uint32(32768)
		buf := make([]uint16, size)
		err = windows.QueryFullProcessImageName(proc, 0, &buf[0], &size)
		windows.CloseHandle(proc)
		if err != nil {
			return false, err
		}
		if strings.EqualFold(windows.UTF16ToString(buf[:size]), path) {
			return true, nil
		}
	}
	if e == windows.ERROR_NO_MORE_FILES {
		return false, nil
	}
	return false, e
}
