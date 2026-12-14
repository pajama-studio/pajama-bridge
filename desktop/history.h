// Newest first. Keep at most three pages in memory. Both native lists use
// the same merge plan, but retain ownership of their platform text objects.
#pragma once
#include <stdbool.h>
#include <stdint.h>

enum { HistoryBatch = 50, HistoryCapacity = 3 * HistoryBatch };
enum HistoryLoad { HistoryLatest, HistoryOlder = 10, HistoryNewer = 11 };
typedef struct {
  int count;
  bool older, newer;
} HistoryWindow;
typedef struct {
  int start, keep, insert, shift;
} HistoryMerge;

// Fetch ahead of the visible edge. Crossing back over an evicted edge uses
// the opposite cursor. Only user scrolling triggers this check.
static int historyEdge(HistoryWindow w, int top) {
  if (w.older && top + 12 >= w.count)
    return HistoryOlder;
  if (w.newer && top <= 8)
    return HistoryNewer;
  return 0;
}

// Return false when the existing native views should be left untouched.
// A slow response must never evict a row that scrolled back into view.
static bool historyMerge(HistoryWindow *w, int load, int top, uint64_t first,
                         int n, uint64_t incoming, HistoryMerge *m) {
  *m = (HistoryMerge){0};
  if (load == HistoryLatest) {
    if (first == incoming)
      return false;
    if (top > 0 || w->newer) {
      w->newer = incoming > first;
      return false;
    }
    *w = (HistoryWindow){n, n == HistoryBatch, false};
    return true;
  }
  if (historyEdge(*w, top) != load)
    return false;
  int excess = w->count + n - HistoryCapacity;
  if (excess < 0)
    excess = 0;
  m->keep = w->count - excess;
  if (load == HistoryOlder) {
    w->older = n == HistoryBatch;
    w->newer |= excess != 0;
    m->start = excess;
    m->insert = m->keep;
    m->shift = -excess;
  } else {
    w->newer = n == HistoryBatch;
    w->older |= excess != 0;
    m->shift = n;
  }
  w->count = m->keep + n;
  return n > 0;
}
