// Native adapter for desktop/panel.rs. Text edits remain real Windows
// controls, with keyboard traversal and OS IME handling.
extern void pb_draw(int, int, int, int, int, int,
                    void (*)(int, int, int, int, int, int, unsigned, unsigned,
                             const WCHAR *));
extern int pb_route(int, int);
static int dpi, page = 1, offset, count, peerCount;
static BOOL attachment[50], selectedAttachment;
static BOOL dark, online;
static WCHAR *rows[50], *selected;
static WCHAR peers[64][40], feedback[ITEM_LENGTH], connection[ITEM_LENGTH],
    memberList[2048], draft[N], draftTo[64];
static uint64_t focusSeq, noticeSeq;
static int px(int n) { return MulDiv(n, dpi, 96); }
static COLORREF rgb(unsigned c) {
  return RGB(c >> 16, (c >> 8) & 255, c & 255);
}
typedef struct {
  int id, kind;
  RECT r;
  COLORREF fg, bg;
  WCHAR label[560];
  HWND h;
} Node;
static Node nodes[52];
static int nodeCount;
static HFONT fonts[4];
static HBRUSH editBrush;
static void statusText(const WCHAR *value) {
  cp(feedback, value);
  if (ctrl(FEEDBACK))
    text(FEEDBACK, value);
  InvalidateRect(window, NULL, FALSE);
}
static void roundBox(HDC dc, RECT r, COLORREF color, int radius) {
  HBRUSH fill = CreateSolidBrush(color);
  HGDIOBJ old = SelectObject(dc, fill),
          pen = SelectObject(dc, GetStockObject(NULL_PEN));
  RoundRect(dc, r.left, r.top, r.right + 1, r.bottom + 1, px(radius),
            px(radius));
  SelectObject(dc, pen);
  SelectObject(dc, old);
  DeleteObject(fill);
}
static void drawLabel(HDC dc, RECT r, const WCHAR *v, COLORREF color, int style,
                      UINT align) {
  HFONT old = SelectObject(dc, fonts[style]);
  SetTextColor(dc, color);
  SetBkMode(dc, TRANSPARENT);
  DrawTextW(dc, v, -1, &r,
            align | DT_SINGLELINE | DT_VCENTER | DT_END_ELLIPSIS | DT_NOPREFIX);
  SelectObject(dc, old);
}
static void renderCanvas(HDC dc) {
  for (int i = 0; i < nodeCount; i++) {
    Node *m = &nodes[i];
    RECT r = m->r;
    if (m->kind == 0)
      roundBox(dc, r, m->bg, m->id < 0 ? 0 : 25);
    if (m->kind == 5)
      DrawIconEx(dc, r.left, r.top, panelIcon ? panelIcon : normalIcon,
                 r.right - r.left, r.bottom - r.top, 0, NULL, DI_NORMAL);
    if (m->kind == 1 || m->kind == 2 || m->kind == 12) {
      drawLabel(dc, r, m->id == FEEDBACK ? feedback : m->label, m->fg,
                m->kind == 2    ? 2
                : m->kind == 12 ? 1
                                : 0,
                DT_LEFT);
    }
  }
}
static void ownerButton(DRAWITEMSTRUCT *d) {
  Node *m = (Node *)GetWindowLongPtrW(d->hwndItem, GWLP_USERDATA);
  if (!m)
    return;
  RECT r = d->rcItem;
  COLORREF base = dark ? RGB(37, 37, 45) : RGB(255, 255, 255);
  if (m->r.top >= px(475))
    base = dark ? RGB(25, 25, 30) : RGB(245, 246, 250);
  HBRUSH brush = CreateSolidBrush(base);
  FillRect(d->hDC, &r, brush);
  DeleteObject(brush);
  roundBox(d->hDC, r, d->itemState & ODS_SELECTED ? RGB(142, 88, 219) : m->bg,
           20);
  if (m->kind == 10) {
    WCHAR preview[560];
    cp(preview, m->label);
    WCHAR *body = wcschr(preview, L'\n');
    if (body)
      *body++ = 0;
    r.left += px(16);
    r.right -= px(16);
    r.bottom = px(27);
    drawLabel(d->hDC, r, preview, dark ? RGB(211, 182, 255) : RGB(111, 61, 180),
              3, DT_LEFT);
    r.top = px(24);
    r.bottom = px(52);
    drawLabel(d->hDC, r, body ? body : L"", m->fg, 0, DT_LEFT);
  } else
    drawLabel(d->hDC, r, m->label, m->fg, 3, DT_CENTER);
  if (d->itemState & ODS_FOCUS) {
    RECT f = d->rcItem;
    InflateRect(&f, -4, -4);
    DrawFocusRect(d->hDC, &f);
  }
}
static void node(int id, int kind, int x, int y, int w, int h, unsigned fg,
                 unsigned bg, const WCHAR *label) {
  Node *m = &nodes[nodeCount++];
  *m = (Node){.id = id,
              .kind = kind,
              .r = {px(x), px(y), px(x + w), px(y + h)},
              .fg = rgb(fg),
              .bg = rgb(bg)};
  if (id == STATUS)
    label = connection;
  if (id == DEVICES)
    label = memberList;
  if (id >= 200 && id < 204 && offset + id - 200 < count)
    label = rows[count - 1 - (offset + id - 200)];
  if (id == 138 && selected)
    label = selected;
  if (id == 139 && selected) {
    WCHAR *body = wcschr(selected, L'\n');
    label = body ? body + 1 : selected;
  }
  if (id == COMPOSE)
    label = draft;
  cp(m->label, label);
  if (id == 138) {
    WCHAR *nl = wcschr(m->label, L'\r');
    if (nl)
      *nl = 0;
  }
  if (kind == 0 || kind == 5 || kind == 1 || kind == 2 || kind == 12)
    return;
  DWORD style = WS_CHILD | WS_VISIBLE | WS_TABSTOP;
  LPCWSTR cls = L"BUTTON";
  if (kind == 6 || kind == 8 || kind == 9) {
    cls = L"EDIT";
    style |= kind == 6 ? ES_PASSWORD | ES_AUTOHSCROLL
                       : ES_MULTILINE | ES_WANTRETURN | WS_VSCROLL |
                             ES_AUTOVSCROLL | (kind == 9 ? ES_READONLY : 0);
    if (kind == 6)
      label = L"";
  } else if (kind == 7) {
    cls = L"COMBOBOX";
    style |= CBS_DROPDOWNLIST | WS_VSCROLL;
  } else
    style |= BS_OWNERDRAW;
  HWND c = CreateWindowExW(0, cls, label, style, px(x), px(y), px(w),
                           px(kind == 7 ? 180 : h), window, (HMENU)(INT_PTR)id,
                           instance, NULL);
  m->h = c;
  SetWindowLongPtrW(c, GWLP_USERDATA, (LONG_PTR)m);
  SendMessageW(c, WM_SETFONT, (WPARAM)font, TRUE);
  if (kind == 6)
    SendMessageW(c, 0x1501, TRUE, (LPARAM)m->label);
  if (kind == 7) {
    int sel = 0;
    for (int i = 0; i < peerCount; i++) {
      SendMessageW(c, CB_ADDSTRING, 0, (LPARAM)peers[i]);
      if (!lstrcmpW(draftTo, peers[i]))
        sel = i;
    }
    SendMessageW(c, CB_SETCURSEL, sel, 0);
  }
}
static void chooseRow(int index) {
  if (index < 0 || index >= count)
    return;
  free(selected);
  selected = _wcsdup(rows[index]);
  focusSeq = ids[index];
  selectedAttachment = attachment[index];
  page = 6;
}
static void rebuild(void) {
  if (ctrl(COMPOSE)) {
    GetDlgItemTextW(window, COMPOSE, draft, N);
    GetDlgItemTextW(window, PEER, draftTo, 64);
  }

  for (int i = 0; i < nodeCount; i++)
    if (nodes[i].h)
      DestroyWindow(nodes[i].h);
  nodeCount = 0;
  if (offset >= count)
    offset = 0;
  int flags = (paired ? 1 : 0) | (paused ? 2 : 0) | (muted ? 16 : 0) |
              (dark ? 32 : 0) | (online ? 64 : 0);
  pb_draw(flags, page, unread, count, offset, selectedAttachment, node);
  RedrawWindow(window, NULL, NULL,
               RDW_INVALIDATE | RDW_ALLCHILDREN | RDW_UPDATENOW);
  if (GetForegroundWindow() == window)
    SetFocus(ctrl(!paired     ? INVITE
                  : page == 3 ? COMPOSE
                  : page == 1 ? 121
                              : 120));
}
static void setTheme(void) {
  DWORD value = 1, sz = sizeof(value);
  RegGetValueW(
      HKEY_CURRENT_USER,
      L"Software\\Microsoft\\Windows\\CurrentVersion\\Themes\\Personalize",
      L"AppsUseLightTheme", RRF_RT_REG_DWORD, NULL, &value, &sz);
  dark = !value;
  if (editBrush)
    DeleteObject(editBrush);
  editBrush = CreateSolidBrush(dark ? RGB(48, 48, 57) : RGB(242, 243, 248));
}
