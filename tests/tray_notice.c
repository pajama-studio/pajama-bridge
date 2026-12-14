// From a VS developer prompt, compile and run without displaying a notification.
// cl /utf-8 /std:c11 tests\tray_notice.c user32.lib shell32.lib gdi32.lib comdlg32.lib advapi32.lib
#define UNICODE
#define _UNICODE
#define WIN32_LEAN_AND_MEAN
#undef NDEBUG
#include <windows.h>
#include <shellapi.h>
#include <assert.h>
#include <stdlib.h>

static NOTIFYICONDATAW last;
static BOOL intercept(DWORD action, const NOTIFYICONDATAW *data) {
  assert(action == NIM_MODIFY);
  last = *data;
  return TRUE;
}

#define Shell_NotifyIconW intercept
#include "../desktop/windows/tray.c"

static int enabled;
void bridge_listening(int value) { enabled = value; }
int bridge_wait(void) { return 1; }

// A tray refresh must never enter Rust or contact a peer.
void bridge_job(int op, const WCHAR *a, size_t na, const WCHAR *b, size_t nb,
                uint64_t seq) { abort(); }
int pb_route(int page, int id) { return id == 120 ? 1 : page; }
void pb_draw(int a, int b, int c, int d, int e,
             void (*emit)(int, int, int, int, int, int, unsigned, unsigned,
                          const WCHAR *)) {
  if (b == 1 && d)
    emit(HISTORY, 10, 42, 151, 516, 252, 0x121212, 0xf2f3f8, L"History");
}

static void batch(int load, int first, int n) {
  result.load = load;
  for (int i = 0; i < n; i++)
    tray_item(3, L"sender → receiver\r\npreview", first - i);
  assert(mergeBatch());
  fillHistory(ctrl(HISTORY));
}

// Exercise an actual Win32 listbox without showing a window, connecting a
// mailbox, touching the user's unread state, or displaying any notifications.
static void testHistory(void) {
  instance = GetModuleHandleW(NULL);
  dpi = 96;
  WNDCLASSW cls = {0};
  cls.hInstance = instance;
  cls.lpfnWndProc = proc;
  cls.lpszClassName = L"BridgeScrollTest";
  assert(RegisterClassW(&cls));
  window = CreateWindowW(cls.lpszClassName, L"", WS_OVERLAPPED, 0, 0, 600, 544,
                         NULL, NULL, instance, NULL);
  assert(window);
  paused = FALSE;
  unread = 7;
  batch(HistoryLatest, 180, 50);
  rebuild();
  HWND list = ctrl(HISTORY);
  assert(list && SendMessageW(list, LB_GETCOUNT, 0, 0) == 50);
  SendMessageW(list, WM_MOUSEWHEEL, MAKEWPARAM(0, -WHEEL_DELTA), 0);
  assert(historyTop > 0);
  SendMessageW(list, WM_VSCROLL, SB_BOTTOM, 0);
  assert(historyPending && historyTop == 46);
  batch(HistoryOlder, 130, 50);
  assert(historyTop == 46 && rows[historyTop].seq == 134);
  SendMessageW(list, WM_VSCROLL, SB_BOTTOM, 0);
  batch(HistoryOlder, 80, 50);
  SendMessageW(list, WM_VSCROLL, SB_BOTTOM, 0);
  batch(HistoryOlder, 30, 30);
  assert(historyTop == 116 && rows[historyTop].seq == 34);
  assert(historyRange.newer && !historyRange.older && historyRange.count == 150);
  SendMessageW(list, WM_VSCROLL, SB_TOP, 0);
  batch(HistoryNewer, 180, 30);
  assert(historyTop == 30 && rows[historyTop].seq == 150);
  result.load = HistoryLatest;
  tray_item(3, L"new", 181);
  assert(!mergeBatch() && historyRange.newer);
  discardBatch();
  assert(historyTop == 30 && unread == 7 && !markRead);
  SendMessageW(list, LB_SETCURSEL, 31, 0);
  SendMessageW(list, WM_KEYDOWN, VK_RETURN, 0);
  assert(page == 6 && focusSeq == 149 && markRead);
  action(120);
  assert(SendMessageW(ctrl(HISTORY), LB_GETTOPINDEX, 0, 0) == 30);
  action(123);
  assert(historyTop == 0 && !historyRange.newer);
  batch(HistoryLatest, 181, 50);
  assert(rows[0].seq == 181 && historyRange.count == 50);
  for (int i = 0; i < historyRange.count; i++)
    free(rows[i].text);
  free(selected);
  // The production WM_DESTROY calls Shell_NotifyIcon. Skip it in this test.
  SetWindowLongPtrW(window, GWLP_WNDPROC, (LONG_PTR)DefWindowProcW);
  DestroyWindow(window);
}

int main(void) {
  const DWORD flags = NIIF_INFO | NIIF_RESPECT_QUIET_TIME | NIIF_NOSOUND;
  assert(tray(NIM_MODIFY, L"New message"));
  assert((last.uFlags & NIF_INFO) && (last.dwInfoFlags & flags) == flags);
  assert((last.uFlags & NIF_MESSAGE) && last.uCallbackMessage == ICON_MSG);
  assert(wcscmp(last.szInfo, L"New message") == 0);

  assert(tray(NIM_MODIFY, NULL));
  assert(!(last.uFlags & NIF_INFO));
  muted = TRUE;
  assert(tray(NIM_MODIFY, L"Hidden message"));
  assert(!(last.uFlags & NIF_INFO) && (last.uFlags & NIF_ICON));
  assert(!last.szInfo[0]);
  paired = online = TRUE;
  listenForInbox();
  assert(enabled && listener);
  HANDLE first = listener;
  listenForInbox();
  assert(listener == first);
  assert(WaitForSingleObject(listener, 5000) == WAIT_OBJECT_0);
  collectListener();
  assert(refresh && !listener);
  refresh = FALSE;
  listenForInbox();
  paused = TRUE;
  assert(WaitForSingleObject(listener, 5000) == WAIT_OBJECT_0);
  collectListener();
  listenForInbox();
  assert(!refresh && !listener);
  testHistory();
  return 0;
}
