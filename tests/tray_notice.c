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
int pb_route(int page, int id) { abort(); }
void pb_draw(int a, int b, int c, int d, int e, int f,
             void (*emit)(int, int, int, int, int, int, unsigned, unsigned,
                          const WCHAR *)) { abort(); }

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
  return 0;
}
