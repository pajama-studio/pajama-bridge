// AppKit integration driver, compiled only for tests. The real CLI and
// mailbox run with a throwaway loopback identity. Don't request OS permissions.
#define main production_main
#include "../desktop/macos/App.m"
#undef main

static int banners = 0;
static NSNumber *lastSeq;
@interface LabApp : BridgeApp
@end
@implementation LabApp
- (void)notify:(NSArray *)rows {
  banners++;
  lastSeq = rows.lastObject[@"seq"];
}
- (void)display:(int)page {
  self.panel.page = page;
  [self paint];
}
@end
static void waitFor(BOOL (^condition)(void)) {
  NSDate *end = [NSDate dateWithTimeIntervalSinceNow:10];
  while (!condition() && end.timeIntervalSinceNow > 0)
    [NSRunLoop.currentRunLoop
        runUntilDate:[NSDate dateWithTimeIntervalSinceNow:.03]];
  if (!condition()) {
    fprintf(stderr, "Panel condition timed out\n");
    exit(2);
  }
}
static void capture(Panel *p, NSString *name) {
  NSString *path = NSProcessInfo.processInfo.environment[@"PANEL_PREVIEWS"];
  if (!path.length)
    return;
  NSView *v = p.window.contentView;
  [v layoutSubtreeIfNeeded];
  [v displayIfNeeded];
  NSBitmapImageRep *rep = [v bitmapImageRepForCachingDisplayInRect:v.bounds];
  [v cacheDisplayInRect:v.bounds toBitmapImageRep:rep];
  [[rep representationUsingType:NSBitmapImageFileTypePNG properties:@{}]
      writeToFile:[path stringByAppendingPathComponent:name]
       atomically:YES];
}
static void press(Panel *p, int idx) {
  NSButton *b = (id)p.fields[@(idx)];
  assert([b isKindOfClass:NSButton.class]);
  [b performClick:nil];
}
int main(void) {
  @autoreleasepool {
    [NSApplication sharedApplication];
    [NSApp setActivationPolicy:NSApplicationActivationPolicyAccessory];
    LabApp *app = [LabApp new];
    app.queue = dispatch_queue_create("test.ui", DISPATCH_QUEUE_SERIAL);
    Panel *p = app.panel = [Panel new];
    p.action = ^(int idx) {
      [app event:idx];
    };
    p.window.appearance = [NSAppearance appearanceNamed:NSAppearanceNameAqua];
    [app paint];
    capture(p, @"join.png");
    NSString *inv = NSProcessInfo.processInfo.environment[@"TEST_INVITE"];
    assert(inv.length && [root() containsString:@"ui-test-"]);
    [(NSTextField *)p.fields[@102] setStringValue:inv];
    press(p, 103);
    waitFor(^BOOL {
      return app.identity != nil;
    });
    [app poll];
    waitFor(^BOOL {
      return !app.polling;
    });
    [app reloadPanel];
    waitFor(^BOOL {
      return p.peers.count == 1;
    });
    press(p, 120);
    press(p, 121);
    [(NSTextView *)p.fields[@106] setString:@"收到，正在检查附件。"];
    capture(p, @"compose.png");
    press(p, 107);
    waitFor(^BOOL {
      return [p.feedback containsString:@"已投递"];
    });
    // A post-connect poll can still be reading the empty inbox. Drain it
    // before blocking the main queue and asking the sender for a new batch.
    [app poll];
    waitFor(^BOOL {
      return !app.polling;
    });
    app.observeInbox = YES;
    [app listen];
    assert(app.listener != nil);
    puts("READY");
    fflush(stdout);
    char c = getchar();
    assert(c == '1');
    waitFor(^BOOL {
      return banners && !app.polling && app.listener;
    });
    puts("NOTIFIED");
    fflush(stdout);
    [app reloadPanel];
    waitFor(^BOOL {
      return p.rows.count >= 4;
    });
    assert(banners == 1 && [app.prefs[@"unread"] intValue] == 3);
    [app paint];
    capture(p, @"inbox.png");
    app.prefs =
        [NSMutableDictionary dictionaryWithContentsOfFile:app.stateFile];
    [app poll];
    waitFor(^BOOL {
      return !app.polling;
    });
    assert(banners == 1);
    [app openMessage:lastSeq];
    waitFor(^BOOL {
      return p.page == 6;
    });
    assert([p.selected[@"seq"] isEqual:lastSeq] && p.selected[@"file"] &&
           [app.prefs[@"unread"] intValue] == 0);
    capture(p, @"detail.png");
    press(p, 110);
    waitFor(^BOOL {
      return [p.feedback containsString:@"校验通过"];
    });
    press(p, 120);
    press(p, 122);
    press(p, 112);
    assert([app.prefs[@"muted"] boolValue]);
    p.window.appearance =
        [NSAppearance appearanceNamed:NSAppearanceNameDarkAqua];
    [app paint];
    capture(p, @"devices.png");
    press(p, 103);
    assert(app.paused && !app.listener);
    capture(p, @"offline.png");
    puts("PAUSED");
    fflush(stdout);
    c = getchar();
    assert(c == '2');
    press(p, 103);
    [app poll];
    waitFor(^BOOL {
      return !app.polling;
    });
    assert(banners == 1 && [app.prefs[@"unread"] intValue] == 1);
    [app stopListening];
    puts("PASS push wakeup, native controls, loopback join/send/get, grouped notification "
         "handoff, cursor reload, detail routing, mute and offline gap");
    return 0;
  }
}
