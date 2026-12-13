// Native notification-area shell. All networking and storage stay on a
// single worker. Only the window thread owns controls and Shell_NotifyIcon.
#define UNICODE
#define _UNICODE
#define WIN32_LEAN_AND_MEAN
#include <commdlg.h>
#include <shellapi.h>
#include <stdint.h>
#include <strsafe.h>
#include <wchar.h>
#include <windows.h>

enum {
  STATUS = 101,
  INVITE,
  CONNECT,
  PEER,
  HISTORY,
  COMPOSE,
  SEND,
  FILESEND,
  ATTACH,
  SAVE,
  FOLDER,
  MUTE,
  SYNC,
  QUIT,
  DEVICES,
  FEEDBACK,
  REFRESH,
  OPEN
};
#define ICON_MSG (WM_APP + 4)
#define ITEM_LENGTH 300
#define N 65536
static HWND window;
static HINSTANCE instance;
static HICON normalIcon, unreadIcon;
static HFONT font;
static UINT explorerRestart;
static BOOL paused, paired, muted, closing, refresh, markRead;
static int unread;
static HANDLE worker;
static unsigned ticks;
static struct {
  int op;
  WCHAR a[N], b[N];
  uint64_t seq;
} task;
static struct {
  WCHAR status[ITEM_LENGTH], error[ITEM_LENGTH], notice[ITEM_LENGTH],
      info[ITEM_LENGTH], folder[32768];
  WCHAR peers[64][40], files[50][ITEM_LENGTH], history[140000], devices[2048];
  int peersN, filesN, paired, muted, unread, clear, hasHistory;
  uint64_t ids[50];
} result;
static uint64_t ids[50];
extern void bridge_job(int, const WCHAR *, size_t, const WCHAR *, size_t,
                       uint64_t);
#define ctrl(id) GetDlgItem(window, id)
#define text(id, s) SetDlgItemTextW(window, id, s)
#define cp(dst, src) StringCchCopyW(dst, ARRAYSIZE(dst), src)
void tray_item(int tag, const WCHAR *value, uint64_t n) {
  switch (tag) {
  case 1:
    cp(result.status, value);
    break;
  case 2:
    if (result.peersN < 64) {
      cp(result.peers[result.peersN], value);
      result.peersN++;
    }
    break;
  case 3:
    StringCchCatW(result.history, ARRAYSIZE(result.history), value);
    break;
  case 4:
    if (result.filesN < 50) {
      cp(result.files[result.filesN], value);
      result.ids[result.filesN++] = n;
    }
    break;
  case 5:
    cp(result.notice, value);
    break;
  case 6:
    result.unread = (int)n;
    break;
  case 7:
    cp(result.info, value);
    result.clear = (int)n;
    break;
  case 8:
    cp(result.error, value);
    break;
  case 9:
    cp(result.folder, value);
    break;
  case 10:
    result.paired = 1;
    break;
  case 11:
    cp(result.devices, value);
    result.hasHistory = 1;
    break;
  case 12:
    cp(result.status, value);
    result.paired = 0;
    break;
  case 13:
    result.muted = (int)n;
    break;
  }
}
static DWORD WINAPI work(void *unused) {
  (void)unused;
  bridge_job(task.op, task.a, wcslen(task.a), task.b, wcslen(task.b), task.seq);
  SecureZeroMemory(&task, sizeof(task));
  return 0;
}
static HICON makeIcon(BOOL alert) {
  // White suspension arc over an indigo tile. A filled amber dot survives
  // at notification-area size, including when Windows suppresses banners.
  BYTE mask[128] = {0};
  DWORD pixels[32 * 32] = {0};
  for (int y = 0; y < 32; y++)
    for (int x = 0; x < 32; x++) {
      int dx = x < 8    ? 8 - x
               : x > 23 ? x - 23
                        : 0,
          dy = y < 8    ? 8 - y
               : y > 23 ? y - 23
                        : 0;
      int i = y * 32 + x;
      if (dx * dx + dy * dy > 63) {
        mask[i / 8] |= (BYTE)(0x80 >> (i % 8));
        continue;
      }
      int u = x - 16, cy = 16 - u * u / 13;
      BOOL line =
          (x >= 4 && x <= 27 && y >= 21 && y <= 23) ||
          (((x >= 6 && x <= 8) || (x >= 23 && x <= 25)) && y >= 8 && y <= 25) ||
          (x >= 8 && x <= 23 && y >= cy - 2 && y <= cy);
      pixels[i] = line ? 0xffffffff : 0xff4549bc;
      if (alert && (x - 25) * (x - 25) + (y - 6) * (y - 6) <= 32)
        pixels[i] = 0xffffb832;
    }
  return CreateIcon(instance, 32, 32, 1, 32, mask, (BYTE *)pixels);
}
static BOOL tray(DWORD action, const WCHAR *notice) {
  NOTIFYICONDATAW d = {0};
  d.cbSize = sizeof(d);
  d.hWnd = window;
  d.uID = 1;
  d.uFlags = NIF_ICON | NIF_MESSAGE | NIF_TIP;
  d.uCallbackMessage = ICON_MSG;
  d.hIcon = unread ? unreadIcon : normalIcon;
  StringCchPrintfW(d.szTip, ARRAYSIZE(d.szTip),
                   L"Pajama Bridge  ·  %d 条未读%s", unread,
                   paused ? L"  ·  已断开" : L"");
  if (notice && *notice && !muted) {
    d.uFlags |= NIF_INFO;
    d.dwInfoFlags = NIIF_INFO | NIIF_RESPECT_QUIET_TIME;
    cp(d.szInfoTitle, L"Pajama Bridge");
    cp(d.szInfo, notice);
  }
  return Shell_NotifyIconW(action, &d);
}
static void update(void) {
  text(CONNECT, paused ? L"重新连接" : paired ? L"断开连接" : L"粘贴后连接");
  text(MUTE, muted ? L"取消静音" : L"静音");
  ShowWindow(ctrl(INVITE), paired ? SW_HIDE : SW_SHOW);
  ShowWindow(ctrl(DEVICES), paired ? SW_SHOW : SW_HIDE);
  WCHAR title[96];
  StringCchPrintfW(title, 96, L"Pajama Bridge    ·    %d 条未读", unread);
  SetWindowTextW(window, title);
  tray(NIM_MODIFY, NULL);
}
static void schedule(int op, const WCHAR *path) {
  if (worker || closing) {
    if (op > 1)
      text(FEEDBACK, L"正在处理上一项，请稍候再试");
    return;
  }
  ZeroMemory(&result, sizeof(result));
  result.unread = unread;
  result.muted = muted;
  result.paired = paired;
  task.op = op;
  if (op == 2) {
    GetDlgItemTextW(window, INVITE, task.a, N);
    text(INVITE, L"");
  }
  if (op == 3 || op == 4) {
    GetDlgItemTextW(window, PEER, task.a, N);
    if (!task.a[0]) {
      text(FEEDBACK, L"请先选择接收设备");
      return;
    }
    if (op == 3)
      GetDlgItemTextW(window, COMPOSE, task.b, N);
    else
      cp(task.b, path);
    if (!task.b[0]) {
      text(FEEDBACK, L"请输入要发送的消息");
      return;
    }
  }
  if (op == 5) {
    LRESULT index = SendDlgItemMessageW(window, ATTACH, CB_GETCURSEL, 0, 0);
    if (index < 0 || index >= 50) {
      text(FEEDBACK, L"请先选择一个收到的附件");
      return;
    }
    task.seq = ids[index];
  }
  if (op > 1 && op != 7 && op != 9)
    text(FEEDBACK, L"处理中…");
  worker = CreateThread(NULL, 0, work, NULL, 0, NULL);
  if (!worker)
    text(FEEDBACK, L"无法启动工作线程");
}
static void finish(void) {
  CloseHandle(worker);
  worker = NULL;
  if (closing) {
    DestroyWindow(window);
    return;
  }
  paired = result.paired;
  muted = result.muted;
  unread = result.unread;
  if (result.folder[0])
    ShellExecuteW(window, L"open", result.folder, NULL, NULL, SW_SHOWNORMAL);
  if (result.info[0])
    text(FEEDBACK, result.info);
  if (result.clear)
    text(COMPOSE, L"");
  if (result.error[0]) {
    text(FEEDBACK, result.error);
    if (!result.status[0])
      text(STATUS, L"连接或操作异常   ·   请检查下方提示");
  }
  if (result.status[0])
    text(STATUS, result.status);
  if (result.hasHistory) {
    WCHAR prior[64] = {0};
    GetDlgItemTextW(window, PEER, prior, 64);
    text(DEVICES, result.devices);
    SendDlgItemMessageW(window, PEER, CB_RESETCONTENT, 0, 0);
    int selected = 0;
    for (int i = 0; i < result.peersN; i++) {
      SendDlgItemMessageW(window, PEER, CB_ADDSTRING, 0,
                          (LPARAM)result.peers[i]);
      if (!lstrcmpW(prior, result.peers[i]))
        selected = i;
    }
    SendDlgItemMessageW(window, PEER, CB_SETCURSEL, selected, 0);
    text(HISTORY, result.history);
    SendDlgItemMessageW(window, HISTORY, EM_SETSEL, (WPARAM)-1, (LPARAM)-1);
    SendDlgItemMessageW(window, HISTORY, EM_LINESCROLL, 0, 100000);
    SendDlgItemMessageW(window, ATTACH, CB_RESETCONTENT, 0, 0);
    for (int i = 0; i < result.filesN; i++) {
      ids[i] = result.ids[i];
      SendDlgItemMessageW(window, ATTACH, CB_ADDSTRING, 0,
                          (LPARAM)result.files[i]);
    }
    if (result.filesN)
      SendDlgItemMessageW(window, ATTACH, CB_SETCURSEL, result.filesN - 1, 0);
  }
  update();
  if (result.notice[0] && !tray(NIM_MODIFY, result.notice))
    text(FEEDBACK, L"通知派发失败，未读记录仍保留");
}
static void reveal(void) {
  ShowWindow(window, SW_RESTORE);
  ShowWindow(window, SW_SHOW);
  SetForegroundWindow(window);
  markRead = TRUE;
}
static void menu(void) {
  HMENU m = CreatePopupMenu();
  AppendMenuW(m, MF_STRING, OPEN, L"打开收件箱");
  AppendMenuW(m, MF_STRING, FOLDER, L"打开收件文件夹");
  AppendMenuW(m, MF_STRING, MUTE, muted ? L"取消静音" : L"静音通知");
  if (paired)
    AppendMenuW(m, MF_STRING, CONNECT, paused ? L"重新连接" : L"断开连接");
  AppendMenuW(m, MF_SEPARATOR, 0, NULL);
  AppendMenuW(m, MF_STRING, QUIT, L"退出 Pajama Bridge");
  POINT p;
  GetCursorPos(&p);
  SetForegroundWindow(window);
  TrackPopupMenu(m, TPM_RIGHTBUTTON, p.x, p.y, 0, window, NULL);
  DestroyMenu(m);
}
static void action(int id) {
  if (id == OPEN) {
    reveal();
    return;
  }
  if (id == QUIT) {
    if (worker) {
      closing = TRUE;
      ShowWindow(window, SW_HIDE);
    } else
      DestroyWindow(window);
    return;
  }
  if (id == FOLDER) {
    schedule(9, NULL);
    return;
  }
  if (id == CONNECT) {
    if (worker) {
      text(FEEDBACK, L"正在处理，请稍候再试");
      return;
    }
    if (!paired) {
      schedule(2, NULL);
      return;
    }
    paused = !paused;
    if (paused)
      text(STATUS, L"已断开   ·   本机身份已保留");
    else {
      text(STATUS, L"正在重新连接…");
      schedule(1, NULL);
    }
    update();
    return;
  }
  if (!paired || paused) {
    text(FEEDBACK, L"请先连接设备");
    return;
  }
  switch (id) {
  case MUTE:
    schedule(6, NULL);
    break;
  case SYNC:
    schedule(8, NULL);
    break;
  case SEND:
    schedule(3, NULL);
    break;
  case SAVE:
    schedule(5, NULL);
    break;
  case REFRESH:
    markRead = TRUE;
    break;
  case FILESEND: {
    WCHAR path[32768] = {0};
    OPENFILENAMEW o = {0};
    o.lStructSize = sizeof(o);
    o.hwndOwner = window;
    o.lpstrFile = path;
    o.nMaxFile = ARRAYSIZE(path);
    o.lpstrTitle = L"选择要发送的文件（最大 64 MiB）";
    o.Flags = OFN_FILEMUSTEXIST | OFN_NOCHANGEDIR;
    if (GetOpenFileNameW(&o))
      schedule(4, path);
    break;
  }
  }
}
static LRESULT CALLBACK proc(HWND h, UINT msg, WPARAM wp, LPARAM lp) {
  if (explorerRestart && msg == explorerRestart) {
    tray(NIM_ADD, NULL);
    return 0;
  }
  switch (msg) {
  case ICON_MSG:
    if (lp == WM_LBUTTONUP || lp == NIN_BALLOONUSERCLICK)
      reveal();
    else if (lp == WM_RBUTTONUP)
      menu();
    return 0;
  case WM_TIMER:
    if (worker && WaitForSingleObject(worker, 0) == WAIT_OBJECT_0) {
      finish();
      return 0;
    }
    if (!worker && !paused && paired) {
      if (markRead) {
        markRead = FALSE;
        refresh = FALSE;
        schedule(7, NULL);
      } else if (refresh || ++ticks >= 40) {
        ticks = 0;
        refresh = FALSE;
        schedule(IsWindowVisible(h) ? 1 : 0, NULL);
      }
    }
    return 0;
  case WM_COMMAND:
    if (HIWORD(wp) == BN_CLICKED)
      action(LOWORD(wp));
    return 0;
  case WM_CLOSE:
    ShowWindow(h, SW_HIDE);
    return 0;
  case WM_DESTROY:
    tray(NIM_DELETE, NULL);
    PostQuitMessage(0);
    return 0;
  case WM_CTLCOLORSTATIC:
    SetBkColor((HDC)wp, GetSysColor(COLOR_WINDOW));
    return (LRESULT)GetSysColorBrush(COLOR_WINDOW);
  }
  return DefWindowProcW(h, msg, wp, lp);
}
static int dpi;
static int px(int n) { return MulDiv(n, dpi, 96); }
static void add(int id, const WCHAR *cls, const WCHAR *label, DWORD extra,
                int x, int y, int w, int h) {
  DWORD style = WS_CHILD | WS_VISIBLE | extra;
  if (lstrcmpW(cls, L"STATIC"))
    style |= WS_TABSTOP;
  HWND child = CreateWindowExW(0, cls, label, style, px(x), px(y), px(w), px(h),
                               window, (HMENU)(INT_PTR)id, instance, NULL);
  SendMessageW(child, WM_SETFONT, (WPARAM)font, TRUE);
}
#define button(id, label, x, y, w)                                             \
  add(id, L"BUTTON", label, BS_PUSHBUTTON, x, y, w, 32)
void tray_main(void) {
  instance = GetModuleHandleW(NULL);
  HANDLE single = CreateMutexW(NULL, FALSE, L"Local\\PajamaBridge.Tray.v1");
  if (GetLastError() == ERROR_ALREADY_EXISTS) {
    HWND prev = FindWindowW(L"PajamaBridgeTray", NULL);
    if (prev)
      PostMessageW(prev, WM_COMMAND, OPEN, 0);
    return;
  }
  SetProcessDPIAware();
  HDC dc = GetDC(NULL);
  dpi = GetDeviceCaps(dc, LOGPIXELSY);
  ReleaseDC(NULL, dc);
  normalIcon = makeIcon(FALSE);
  unreadIcon = makeIcon(TRUE);
  explorerRestart = RegisterWindowMessageW(L"TaskbarCreated");
  WNDCLASSW cls = {0};
  cls.hInstance = instance;
  cls.hIcon = normalIcon;
  cls.lpfnWndProc = proc;
  cls.lpszClassName = L"PajamaBridgeTray";
  cls.hCursor = LoadCursorW(NULL, IDC_ARROW);
  cls.hbrBackground = GetSysColorBrush(COLOR_WINDOW);
  RegisterClassW(&cls);
  font = CreateFontW(-px(14), 0, 0, 0, FW_NORMAL, 0, 0, 0, DEFAULT_CHARSET, 0,
                     0, CLEARTYPE_QUALITY, 0, L"Microsoft YaHei UI");
  DWORD style = WS_CAPTION | WS_SYSMENU | WS_MINIMIZEBOX;
  RECT r = {0, 0, px(594), px(568)};
  AdjustWindowRect(&r, style, FALSE);
  window = CreateWindowW(cls.lpszClassName, L"Pajama Bridge", style,
                         CW_USEDEFAULT, CW_USEDEFAULT, r.right - r.left,
                         r.bottom - r.top, NULL, NULL, instance, NULL);
  add(STATUS, L"STATIC", L"正在读取本机身份…", SS_ENDELLIPSIS, 20, 18, 422, 24);
  button(CONNECT, L"连接", 448, 12, 126);
  add(INVITE, L"EDIT", L"", ES_PASSWORD | ES_AUTOHSCROLL | WS_BORDER, 20, 52,
      554, 30);
  SendDlgItemMessageW(window, INVITE, 0x1501, TRUE,
                      (LPARAM)L"在此粘贴由 Mac 生成的一次性邀请");
  add(DEVICES, L"STATIC", L"", SS_ENDELLIPSIS, 20, 56, 554, 24);
  add(0, L"STATIC", L"最近 50 条记录    ·    时间为 UTC", 0, 20, 98, 380, 22);
  button(REFRESH, L"查看并标已读", 448, 88, 126);
  add(HISTORY, L"EDIT", L"",
      ES_MULTILINE | ES_READONLY | WS_VSCROLL | WS_BORDER, 20, 128, 554, 160);
  add(ATTACH, L"COMBOBOX", L"", CBS_DROPDOWNLIST | WS_VSCROLL, 20, 300, 318,
      180);
  button(SAVE, L"保存附件", 346, 296, 106);
  button(FOLDER, L"收件文件夹", 462, 296, 112);
  add(0, L"STATIC", L"发送给", 0, 20, 350, 70, 24);
  add(PEER, L"COMBOBOX", L"", CBS_DROPDOWNLIST | WS_VSCROLL, 100, 346, 226,
      170);
  button(FILESEND, L"发送文件…", 346, 342, 106);
  button(SEND, L"发送消息", 462, 342, 112);
  add(COMPOSE, L"EDIT", L"",
      ES_MULTILINE | ES_WANTRETURN | WS_VSCROLL | WS_BORDER, 20, 384, 554, 78);
  add(FEEDBACK, L"STATIC",
      L"首次使用请在主机生成邀请。可在 Windows 设置中允许通知。",
      SS_ENDELLIPSIS, 20, 474, 554, 36);
  button(MUTE, L"静音", 20, 520, 104);
  button(SYNC, L"补发队列", 134, 520, 108);
  button(QUIT, L"退出", 462, 520, 112);
  if (!tray(NIM_ADD, NULL))
    text(FEEDBACK, L"托盘图标不可用，请检查 Windows 通知区域设置");
  update();
  ShowWindow(window, SW_SHOW);
  SetTimer(window, 1, 100, NULL);
  schedule(1, NULL);
  MSG m;
  while (GetMessageW(&m, NULL, 0, 0) > 0) {
    if (!IsDialogMessageW(window, &m)) {
      TranslateMessage(&m);
      DispatchMessageW(&m);
    }
  }
  DeleteObject(font);
  DestroyIcon(normalIcon);
  DestroyIcon(unreadIcon);
  CloseHandle(single);
}
