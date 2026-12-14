// A single native listbox handles wheel, thumb, focus and keyboard input.
// The OS requests paint only for visible rows. No child button per message.
static Row rows[HistoryCapacity];
static HistoryWindow historyRange;
static int historyTop;
static uint64_t historySelection;
static BOOL historyPending;
static WNDPROC listProc;

static void discardBatch(void) {
  for (int i = 0; i < result.rowCount; i++)
    free(result.rows[i].text);
  result.rowCount = 0;
}
static BOOL mergeBatch(void) {
  int old = historyRange.count;
  HistoryMerge m;
  if (!historyMerge(&historyRange, result.load, historyTop,
                    old ? rows[0].seq : 0, result.rowCount,
                    result.rowCount ? result.rows[0].seq : 0, &m))
    return FALSE;
  for (int i = 0; i < old; i++)
    if (i < m.start || i >= m.start + m.keep)
      free(rows[i].text);
  memmove(rows + (m.insert ? 0 : result.rowCount), rows + m.start,
          m.keep * sizeof(Row));
  memcpy(rows + m.insert, result.rows, result.rowCount * sizeof(Row));
  result.rowCount = 0; // ownership transferred to the window
  historyTop += m.shift;
  return TRUE;
}
static COLORREF historyBackground(void) {
  return dark ? RGB(37, 37, 45) : RGB(255, 255, 255);
}
static void drawHistory(DRAWITEMSTRUCT *d) {
  RECT r = d->rcItem;
  SetDCBrushColor(d->hDC, historyBackground());
  FillRect(d->hDC, &r, GetStockObject(DC_BRUSH));
  if (d->itemID >= (UINT)historyRange.count)
    return;
  Node *m = (Node *)GetWindowLongPtrW(d->hwndItem, GWLP_USERDATA);
  if (!m)
    return;
  r.bottom -= px(7);
  COLORREF highlight = dark ? RGB(57, 48, 72) : RGB(238, 231, 251);
  roundBox(d->hDC, r, (d->itemState & ODS_SELECTED) ? highlight : m->bg, 20);
  if (d->itemState & ODS_FOCUS) {
    RECT f = r;
    InflateRect(&f, -4, -4);
    DrawFocusRect(d->hDC, &f);
  }
  WCHAR preview[560];
  cp(preview, rows[d->itemID].text);
  WCHAR *body = wcschr(preview, L'\n');
  if (body)
    *body++ = 0;
  preview[wcscspn(preview, L"\r")] = 0;
  if (body)
    body[wcscspn(body, L"\r\n")] = 0;
  r.left += px(16);
  r.right -= px(16);
  r.bottom = r.top + px(27);
  drawLabel(d->hDC, r, preview, dark ? RGB(211, 182, 255) : RGB(111, 61, 180),
            3, DT_LEFT);
  r.bottom = r.top + px(52);
  r.top += px(24);
  drawLabel(d->hDC, r, body ? body : L"", m->fg, 0, DT_LEFT);
}
static void fillHistory(HWND list) {
  if (!list)
    return;
  SendMessageW(list, WM_SETREDRAW, FALSE, 0);
  SendMessageW(list, LB_RESETCONTENT, 0, 0);
  for (int i = 0; i < historyRange.count; i++) {
    WCHAR label[560];
    cp(label, rows[i].text);
    SendMessageW(list, LB_ADDSTRING, 0, (LPARAM)label);
    if (historySelection == rows[i].seq)
      SendMessageW(list, LB_SETCURSEL, i, 0);
  }
  SendMessageW(list, LB_SETTOPINDEX, historyTop, 0);
  SendMessageW(list, WM_SETREDRAW, TRUE, 0);
  InvalidateRect(list, NULL, TRUE);
}
static void jumpToLatest(void) {
  historyRange.newer = historyPending = FALSE;
  historySelection = historyTop = 0;
  HWND list = ctrl(HISTORY);
  if (list) {
    SendMessageW(list, LB_SETCURSEL, (WPARAM)-1, 0);
    SendMessageW(list, LB_SETTOPINDEX, 0, 0);
    SetFocus(list);
  }
}
static LRESULT CALLBACK historyProc(HWND list, UINT msg, WPARAM wp, LPARAM lp) {
  if (msg == WM_GETDLGCODE && (wp == VK_RETURN || wp == VK_SPACE))
    return DLGC_WANTMESSAGE;
  BOOL activate = msg == WM_KEYDOWN && (wp == VK_RETURN || wp == VK_SPACE);
  if (msg == WM_LBUTTONUP && GetCapture() == list) {
    DWORD hit = (DWORD)SendMessageW(list, LB_ITEMFROMPOINT, 0, lp);
    activate = !HIWORD(hit) && LOWORD(hit) < historyRange.count;
  }
  LRESULT value = 0;
  if (!activate || msg == WM_LBUTTONUP)
    value = CallWindowProcW(listProc, list, msg, wp, lp);
  if (msg == WM_VSCROLL || msg == WM_MOUSEWHEEL || msg == WM_KEYDOWN ||
      msg == WM_LBUTTONUP) {
    historyTop = (int)SendMessageW(list, LB_GETTOPINDEX, 0, 0);
    int i = (int)SendMessageW(list, LB_GETCURSEL, 0, 0);
    historySelection = i >= 0 && i < historyRange.count ? rows[i].seq : 0;
    historyPending = historyEdge(historyRange, historyTop) != 0;
    if (activate && historySelection)
      SendMessageW(window, WM_COMMAND, HISTORY, (LPARAM)list);
  }
  return value;
}
static void createHistory(Node *m) {
  DWORD style = WS_CHILD | WS_VISIBLE | WS_TABSTOP | WS_VSCROLL |
                LBS_NOINTEGRALHEIGHT | LBS_OWNERDRAWFIXED | LBS_HASSTRINGS;
  int pitch = (m->r.bottom - m->r.top) / 4;
  HWND list = CreateWindowExW(0, L"LISTBOX", L"消息历史", style, m->r.left,
                              m->r.top, m->r.right - m->r.left, pitch * 4,
                              window, (HMENU)(INT_PTR)HISTORY, instance, NULL);
  m->h = list;
  SetWindowLongPtrW(list, GWLP_USERDATA, (LONG_PTR)m);
  listProc =
      (WNDPROC)SetWindowLongPtrW(list, GWLP_WNDPROC, (LONG_PTR)historyProc);
  SendMessageW(list, LB_SETITEMHEIGHT, 0, pitch);
  fillHistory(list);
}
