// Native notification-area shell. A read-only listener wakes the single
// state writer. Only the window thread owns controls and Shell_NotifyIcon.
#define UNICODE
#define _UNICODE
#define WIN32_LEAN_AND_MEAN
#include <windows.h>

#include <commdlg.h>
#include <shellapi.h>
#include <stdint.h>
#include <strsafe.h>
#include <wchar.h>
#include "../history.h"

typedef struct {
  uint64_t seq;
  WCHAR *text;
  BOOL attachment;
} Row;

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
#define INBOX_READY (WM_APP + 5)
#define ITEM_LENGTH 300
#define N 65536
static HWND window;
static Row noticeRow;
static HINSTANCE instance;
static HICON normalIcon, unreadIcon, panelIcon;
static HFONT font;
static UINT explorerRestart;
static BOOL paused, paired, muted, closing, refresh, markRead;
static int unread;
static HANDLE worker, listener;
static unsigned ticks;
static struct {
  int op;
  WCHAR a[N], b[N];
  uint64_t seq;
} task;
static struct {
  WCHAR status[ITEM_LENGTH], error[ITEM_LENGTH], notice[ITEM_LENGTH],
      info[ITEM_LENGTH], folder[32768];
  WCHAR peers[64][40], devices[2048];
  Row rows[HistoryBatch];
  int rowCount, peersN, paired, muted, unread, clear, hasHistory, load;
  uint64_t noticeID;
} result;
extern void bridge_job(int, const WCHAR *, size_t, const WCHAR *, size_t,
                       uint64_t);
#define ctrl(id) GetDlgItem(window, id)
#define text(id, s) SetDlgItemTextW(window, id, s)
#define cp(dst, src) StringCchCopyW(dst, ARRAYSIZE(dst), src)
#include "panel.h"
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
    if (result.rowCount < HistoryBatch) {
      Row *row = &result.rows[result.rowCount++];
      row->seq = n;
      row->text = _wcsdup(value);
      if (!row->text)
        cp(result.error, L"内存不足，未载入消息");
    }
    break;
  case 4:
    if (result.rowCount < HistoryBatch)
      result.rows[result.rowCount].attachment = TRUE;
    break;
  case 5:
    result.noticeID = n;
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
  PostMessageW(window, INBOX_READY, 0, 0);
  return 0;
}
static HICON makeIcon(BOOL alert) {
  HICON icon =
      (HICON)LoadImageW(instance, MAKEINTRESOURCEW(101), IMAGE_ICON, 32, 32, 0);
  if (!alert || !icon)
    return icon;
  ICONINFO info;
  if (!GetIconInfo(icon, &info))
    return icon;
  DWORD pixels[1024];
  if (info.hbmColor &&
      GetBitmapBits(info.hbmColor, sizeof(pixels), pixels) == sizeof(pixels)) {
    for (int y = 0; y < 13; y++)
      for (int x = 19; x < 32; x++)
        if ((x - 25) * (x - 25) + (y - 6) * (y - 6) <= 34)
          pixels[y * 32 + x] = 0xffff7025;
    SetBitmapBits(info.hbmColor, sizeof(pixels), pixels);
    HICON updated = CreateIconIndirect(&info);
    if (updated) {
      DestroyIcon(icon);
      icon = updated;
    }
  }
  DeleteObject(info.hbmColor);
  DeleteObject(info.hbmMask);
  return icon;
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
    d.dwInfoFlags = NIIF_INFO | NIIF_RESPECT_QUIET_TIME | NIIF_NOSOUND;
    cp(d.szInfoTitle, L"Pajama Bridge");
    cp(d.szInfo, notice);
  }
  return Shell_NotifyIconW(action, &d);
}
static void update(void) {
  WCHAR title[96];
  StringCchPrintfW(title, 96, L"Pajama Bridge    ·    %d 条未读", unread);
  SetWindowTextW(window, title);
  tray(NIM_MODIFY, NULL);
}
static void schedule(int op, const WCHAR *path) {
  if (worker || closing) {
    if (op > 1)
      statusText(L"正在处理上一项，请稍候再试");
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
      statusText(L"请先选择接收设备");
      return;
    }
    if (op == 3)
      GetDlgItemTextW(window, COMPOSE, task.b, N);
    else
      cp(task.b, path);
    if (!task.b[0]) {
      statusText(L"请输入要发送的消息");
      return;
    }
  }
  if (op == 5)
    task.seq = focusSeq;
  if (op == HistoryOlder || op == HistoryNewer) {
    result.load = op;
    task.seq = rows[op == HistoryOlder ? historyRange.count - 1 : 0].seq;
  }
  if (op == 2 || op == 3 || op == 4 || op == 5 || op == 8)
    statusText(L"处理中…");
  worker = CreateThread(NULL, 0, work, NULL, 0, NULL);
  if (!worker)
    statusText(L"无法启动工作线程");
}
extern int bridge_wait(void);
extern void bridge_listening(int enabled);

static DWORD WINAPI waitForInbox(LPVOID unused) {
  (void)unused;
  DWORD ready = (DWORD)bridge_wait();
  if (window)
    PostMessageW(window, INBOX_READY, 0, 0);
  return ready;
}
static void listenForInbox(void) {
  if (listener || !online || !paired || paused || closing)
    return;
  bridge_listening(1);
  listener = CreateThread(NULL, 0, waitForInbox, NULL, 0, NULL);
  if (!listener)
    bridge_listening(0);
  ticks = 0;
}
static void collectListener(void) {
  if (!listener || WaitForSingleObject(listener, 0) != WAIT_OBJECT_0)
    return;
  DWORD ready = 0;
  GetExitCodeThread(listener, &ready);
  CloseHandle(listener);
  listener = NULL;
  ticks = 0;
  if (ready && !paused && !closing)
    refresh = TRUE;
}
static void finish(void) {
  CloseHandle(worker);
  worker = NULL;
  if (closing) {
    discardBatch();
    DestroyWindow(window);
    return;
  }
  if (result.load) {
    if (result.error[0])
      statusText(result.error);
    else if (mergeBatch())
      fillHistory(ctrl(HISTORY));
    discardBatch();
    return;
  }
  BOOL prevPaired = paired;
  int prevUnread = unread;
  BOOL prevOnline = online;
  paired = result.paired;
  muted = result.muted;
  unread = result.unread;
  if (result.folder[0])
    ShellExecuteW(window, L"open", result.folder, NULL, NULL, SW_SHOWNORMAL);

  if (result.info[0])
    statusText(result.info);
  if (result.clear) {
    text(COMPOSE, L"");
    draft[0] = 0;
    jumpToLatest();
    page = 1;
  }
  if (result.error[0]) {
    statusText(result.error);
    online = FALSE;
  }
  if (result.status[0]) {
    online = paired;
    cp(connection, result.status);
    if (!prevOnline && online && !result.info[0])
      statusText(L"");
  }
  BOOL changed = FALSE;
  if (result.hasHistory && !result.error[0]) {
    cp(memberList, result.devices);
    if (result.noticeID) {
      free(noticeRow.text);
      noticeRow = (Row){0};
      for (int i = 0; i < result.rowCount; i++)
        if (result.rows[i].seq == result.noticeID) {
          noticeRow = result.rows[i];
          noticeRow.text = _wcsdup(noticeRow.text);
        }
    }
    changed = mergeBatch();
    peerCount = result.peersN;
    memcpy(peers, result.peers, sizeof(peers));
  }
  discardBatch();
  if (result.noticeID)
    noticeSeq = result.noticeID;
  if (result.noticeID)
    statusText(L"有新消息，点击通知或打开收件箱查看");
  if ((page == 1 && (changed || prevUnread != unread)) || prevPaired != paired ||
      result.clear || page == 4 || prevOnline != online) {
    if (IsWindowVisible(window))
      rebuild();
  }
  update();
  listenForInbox();
  if (result.notice[0] && !tray(NIM_MODIFY, result.notice))
    statusText(L"通知派发失败，未读记录仍保留");
}
static void reveal(void) {
  ShowWindow(window, SW_RESTORE);
  ShowWindow(window, SW_SHOW);
  SetForegroundWindow(window);
  if (!paused && paired) {
    refresh = TRUE;
    if (page == 6)
      markRead = TRUE;
  }
  rebuild();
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
  if (id == HISTORY) {
    int row = (int)SendMessageW(ctrl(HISTORY), LB_GETCURSEL, 0, 0);
    if (row >= 0 && row < historyRange.count) {
      chooseRow(rows[row]);
      markRead = TRUE;
      rebuild();
    }
    return;
  }
  if (id == 123) {
    jumpToLatest();
    refresh = TRUE;
    return;
  }
  if (id == 140 && selected) {
    WCHAR from[40] = {0}, to[40] = {0};
    if (swscanf(selected, L"#%*d %39ls → %39ls", from, to) == 2) {
      for (int i = 0; i < peerCount; i++)
        if (!lstrcmpW(peers[i], from) || !lstrcmpW(peers[i], to)) {
          cp(draftTo, peers[i]);
          break;
        }
    }
  }
  int next = pb_route(page, id);
  if (next != page) {
    page = next;
    rebuild();
    return;
  }

  if (id == OPEN) {
    reveal();
    return;
  }
  if (id == QUIT) {
    bridge_listening(0);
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
      statusText(L"正在处理，请稍候再试");
      return;
    }
    if (!paired) {
      schedule(2, NULL);
      return;
    }
    paused = !paused;
    if (paused) {
      bridge_listening(0);
      text(STATUS, L"已断开   ·   本机身份已保留");
    } else {
      text(STATUS, L"正在重新连接…");
      schedule(1, NULL);
    }
    update();
    rebuild();
    return;
  }
  if (!paired || paused) {
    statusText(L"请先连接设备");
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
  case WM_SETTINGCHANGE:
    setTheme();
    rebuild();
    return 0;
  case WM_PAINT: {
    PAINTSTRUCT paint;
    HDC dc = BeginPaint(h, &paint);
    renderCanvas(dc);
    EndPaint(h, &paint);
    return 0;
  }
  case WM_CTLCOLORLISTBOX:
    if ((HWND)lp == ctrl(HISTORY)) {
      SetDCBrushColor((HDC)wp, historyBackground());
      return (LRESULT)GetStockObject(DC_BRUSH);
    }
    break;
  case WM_DRAWITEM:
    if (wp == HISTORY)
      drawHistory((DRAWITEMSTRUCT *)lp);
    else
      ownerButton((DRAWITEMSTRUCT *)lp);
    return TRUE;
  case WM_CTLCOLOREDIT:
  case WM_CTLCOLORSTATIC:
    SetTextColor((HDC)wp, dark ? RGB(247, 247, 252) : RGB(18, 18, 18));
    SetBkColor((HDC)wp, dark ? RGB(48, 48, 57) : RGB(242, 243, 248));
    return (LRESULT)editBrush;
  case ICON_MSG:
    if (lp == NIN_BALLOONUSERCLICK) {
      statusText(L"");
      page = 1;
      if (noticeRow.seq == noticeSeq && noticeRow.text)
        chooseRow(noticeRow);
      else
        for (int i = 0; i < historyRange.count; i++)
          if (rows[i].seq == noticeSeq)
            chooseRow(rows[i]);
    }

    if (lp == WM_LBUTTONUP || lp == NIN_BALLOONUSERCLICK)
      reveal();
    else if (lp == WM_RBUTTONUP)
      menu();
    return 0;
  case INBOX_READY:
  case WM_TIMER:
    collectListener();
    if (worker && WaitForSingleObject(worker, 0) == WAIT_OBJECT_0) {
      finish();
      return 0;
    }
    if (!worker && !paused && paired) {
      if (markRead) {
        markRead = FALSE;
        refresh = FALSE;
        schedule(7, NULL);
      } else if (historyPending && ctrl(HISTORY)) {
        historyPending = FALSE;
        int load = historyEdge(historyRange, historyTop);
        if (load)
          schedule(load, NULL);
      } else if (refresh || (msg == WM_TIMER && ++ticks >= (listener ? 200u : 40u))) {
        if (listener && ticks >= 200u)
          bridge_listening(0);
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
    bridge_listening(0);
    if (listener)
      CloseHandle(listener);
    tray(NIM_DELETE, NULL);
    PostQuitMessage(0);
    return 0;
  }
  return DefWindowProcW(h, msg, wp, lp);
}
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
  RECT area;
  SystemParametersInfoW(SPI_GETWORKAREA, 0, &area, 0);
  dpi = min(dpi, min((area.right - area.left) * 96 / 610,
                     (area.bottom - area.top - 40) * 96 / 544));
  setTheme();
  normalIcon = makeIcon(FALSE);
  panelIcon = (HICON)LoadImageW(instance, MAKEINTRESOURCEW(101), IMAGE_ICON,
                                256, 256, 0);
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
  fonts[0] = font;
  for (int i = 1; i <= 3; i++)
    fonts[i] = CreateFontW(-px(i == 1   ? 19
                               : i == 2 ? 25
                                        : 14),
                           0, 0, 0, FW_SEMIBOLD, 0, 0, 0, DEFAULT_CHARSET, 0, 0,
                           CLEARTYPE_QUALITY, 0, L"Microsoft YaHei UI");
  DWORD style = WS_CLIPCHILDREN | WS_CAPTION | WS_SYSMENU | WS_MINIMIZEBOX;
  RECT r = {0, 0, px(600), px(544)};
  AdjustWindowRect(&r, style, FALSE);
  window = CreateWindowW(cls.lpszClassName, L"Pajama Bridge", style,
                         CW_USEDEFAULT, CW_USEDEFAULT, r.right - r.left,
                         r.bottom - r.top, NULL, NULL, instance, NULL);
  rebuild();
  if (!tray(NIM_ADD, NULL))
    statusText(L"托盘图标不可用，请检查 Windows 通知区域设置");
  update();
  ShowWindow(window, SW_SHOW);
  SetTimer(window, 1, 100, NULL);
  schedule(1, NULL);
  MSG m;
  while (GetMessageW(&m, NULL, 0, 0) > 0) {
    if (m.message == WM_MOUSEWHEEL && ctrl(HISTORY))
      m.hwnd = ctrl(HISTORY);
    if (!IsDialogMessageW(window, &m)) {
      TranslateMessage(&m);
      DispatchMessageW(&m);
    }
  }
  for (int i = 0; i < 4; i++)
    DeleteObject(fonts[i]);
  DeleteObject(editBrush);
  free(noticeRow.text);
  free(selected);
  for (int i = 0; i < historyRange.count; i++)
    free(rows[i].text);
  if (panelIcon)
    DestroyIcon(panelIcon);
  DestroyIcon(normalIcon);
  DestroyIcon(unreadIcon);
  CloseHandle(single);
}
