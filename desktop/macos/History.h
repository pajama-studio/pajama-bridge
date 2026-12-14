#include "../history.h"

static const CGFloat rowPitch = 63;
@interface BridgeTable : NSTableView
@end
@implementation BridgeTable
- (void)keyDown:(NSEvent *)event {
  if (self.selectedRow >= 0 &&
      (event.keyCode == 36 || event.keyCode == 76 || event.keyCode == 49))
    [self sendAction:self.action to:self.target];
  else
    [super keyDown:event];
}
@end

// Keep the clip view alive across navigation. AppKit owns momentum, scroll
// indicators, accessibility, and reuse of the small set of visible cells.
@interface BridgeHistory
    : NSScrollView <NSTableViewDelegate, NSTableViewDataSource>
@property(strong) BridgeTable *table;
@property(copy) NSArray<NSDictionary *> *rows;
@property(copy) void (^open)(NSDictionary *);
@property(copy) void (^load)(int);
@property(strong) NSColor *ink, *surface;
@property HistoryWindow range;
@property BOOL adjusting;
- (void)jumpToLatest;
- (BOOL)merge:(NSArray *)batch load:(int)load;
@end
@implementation BridgeHistory
- (instancetype)init {
  if ((self = [super initWithFrame:NSMakeRect(0, 0, 516, 252)])) {
    self.hasVerticalScroller = YES;
    self.autohidesScrollers = YES;
    self.drawsBackground = NO;
    self.borderType = NSNoBorder;
    _table = [[BridgeTable alloc] initWithFrame:self.contentView.bounds];
    _table.headerView = nil;
    _table.style = NSTableViewStylePlain;
    _table.backgroundColor = NSColor.clearColor;
    _table.rowHeight = rowPitch - 7;
    _table.intercellSpacing = NSMakeSize(0, 7);
    _table.columnAutoresizingStyle = NSTableViewUniformColumnAutoresizingStyle;
    _table.autoresizingMask = NSViewWidthSizable;
    NSTableColumn *column =
        [[NSTableColumn alloc] initWithIdentifier:@"message"];
    column.width = NSWidth(self.contentView.bounds);
    [_table addTableColumn:column];
    _table.accessibilityLabel = @"消息历史";
    _table.delegate = self;
    _table.dataSource = self;
    _table.target = self;
    _table.action = @selector(openRow:);
    self.documentView = _table;
    self.contentView.postsBoundsChangedNotifications = YES;
    [NSNotificationCenter.defaultCenter
        addObserver:self
           selector:@selector(didScroll:)
               name:NSViewBoundsDidChangeNotification
             object:self.contentView];
  }
  return self;
}
- (NSInteger)numberOfRowsInTableView:(NSTableView *)view {
  return self.rows.count;
}
- (NSView *)tableView:(NSTableView *)table
    viewForTableColumn:(NSTableColumn *)col
                   row:(NSInteger)row {
  NSTableCellView *cell = [table makeViewWithIdentifier:col.identifier
                                                  owner:self];
  if (!cell) {
    cell =
        [[NSTableCellView alloc] initWithFrame:NSMakeRect(0, 0, col.width, 56)];
    cell.identifier = col.identifier;
    cell.wantsLayer = YES;
    cell.layer.cornerRadius = 10;
    for (int i = 0; i < 2; i++) {
      NSTextField *line = [NSTextField labelWithString:@""];
      line.frame = NSMakeRect(15, i ? 7 : 30, col.width - 30, 19);
      line.autoresizingMask = NSViewWidthSizable;
      line.font = [NSFont systemFontOfSize:i ? 14 : 12
                                    weight:NSFontWeightMedium];
      line.lineBreakMode = NSLineBreakByTruncatingTail;
      [cell addSubview:line];
    }
  }
  NSDictionary *m = self.rows[row];
  cell.layer.backgroundColor = self.surface.CGColor;
  NSTextField *header = (id)cell.subviews[0], *preview = (id)cell.subviews[1];
  header.textColor = NSColor.secondaryLabelColor;
  header.stringValue = heading(m);
  preview.textColor = self.ink;
  preview.stringValue = [content(m) stringByReplacingOccurrencesOfString:@"\n"
                                                              withString:@" "];
  return cell;
}
- (void)openRow:(NSTableView *)table {
  NSInteger i = table.clickedRow >= 0 ? table.clickedRow : table.selectedRow;
  if (i >= 0 && i < (NSInteger)self.rows.count && self.open)
    self.open(self.rows[i]);
}
- (int)topRow {
  return (int)floor(MAX(0, self.contentView.bounds.origin.y) / rowPitch);
}
- (void)didScroll:(NSNotification *)note {
  if (self.adjusting || !self.window || !self.load)
    return;
  int direction = historyEdge(self.range, self.topRow);
  if (direction)
    self.load(direction);
}
- (void)jumpToLatest {
  self.adjusting = YES;
  _range.newer = false;
  [self.table deselectAll:nil];
  [self.table scrollPoint:NSZeroPoint];
  self.adjusting = NO;
}
- (BOOL)merge:(NSArray *)batch load:(int)load {
  CGFloat y = MAX(0, self.contentView.bounds.origin.y);
  HistoryMerge m;
  if (!historyMerge(&_range, load, y > 0 ? MAX(1, self.topRow) : 0,
                    [self.rows.firstObject[@"seq"] unsignedLongLongValue],
                    (int)batch.count,
                    [batch.firstObject[@"seq"] unsignedLongLongValue], &m))
    return NO;
  self.adjusting = YES;
  NSArray *kept =
      [self.rows subarrayWithRange:NSMakeRange(m.start, m.keep)] ?: @[];
  self.rows = m.insert ? [kept arrayByAddingObjectsFromArray:batch]
                       : [batch arrayByAddingObjectsFromArray:kept];
  NSInteger selected = self.table.selectedRow;
  [self.table reloadData];
  if (selected >= m.start && selected < m.start + m.keep)
    [self.table
            selectRowIndexes:[NSIndexSet indexSetWithIndex:selected + m.shift]
        byExtendingSelection:NO];
  else
    [self.table deselectAll:nil];
  [self.table scrollPoint:NSMakePoint(0, MAX(0, y + m.shift * rowPitch))];
  self.adjusting = NO;
  return YES;
}
@end
