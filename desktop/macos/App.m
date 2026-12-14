#import <Cocoa/Cocoa.h>
#import <UserNotifications/UserNotifications.h>
#include <arpa/inet.h>
#include <ifaddrs.h>
#include <net/if.h>

typedef void (^Result)(NSDictionary *);
static NSString *const appTitle = @"Pajama Bridge";
static NSString *tool(void) {
  return [NSBundle.mainBundle.executablePath.stringByDeletingLastPathComponent
      stringByAppendingPathComponent:@"bridge"];
}
static NSString *root(void) {
  NSString *p = NSProcessInfo.processInfo.environment[@"PAJAMA_BRIDGE_HOME"];
  return [(p.length ? p
                    : [NSHomeDirectory()
                          stringByAppendingPathComponent:
                              @"Library/Application Support/PajamaBridge"])
      stringByAppendingPathComponent:@"v1"];
}
static NSString *download(void) {
  NSString *p =
      NSProcessInfo.processInfo.environment[@"PAJAMA_BRIDGE_DOWNLOADS"];
  return p.length
             ? p
             : [NSHomeDirectory()
                   stringByAppendingPathComponent:@"Downloads/Pajama Bridge"];
}
static NSString *describe(NSString *code) {
  NSDictionary *m = @{
    @"upgrade_host" : @"请更新信箱主机以查看更早的消息",
    @"network_error" : @"无法连接，请检查主机和局域网",
    @"invalid_invite" : @"邀请无效、过期或已使用，请重新生成",
    @"untrusted_server" : @"证书不匹配，请核对邀请和系统时间",
    @"unauthorized" : @"设备凭据已失效或已撤销",
    @"file_exists" : @"收件夹已有同名文件，请先移走旧文件",
    @"name_taken" : @"设备名已被使用或撤销，请使用新名字",
    @"invalid_name" :
        @"请使用小写字母开头的设备名，只含小写字母、数字、下划线和短横线",
    @"too_large" : @"文件上限 64 MiB，消息上限 64 KiB",
    @"insecure_home" : @"设备目录权限不安全",
    @"invalid_text" : @"请输入非空消息",
    @"sync_incomplete" : @"补发未全部成功，未完成的项目已保留",
    @"already_running" : @"信箱已由其他进程启动",
    @"not_configured" : @"尚未配置"
  };
  return m[code] ?: @"操作未完成，请检查输入和本机磁盘";
}
static NSArray *addresses(void) {
  NSMutableOrderedSet *out = [NSMutableOrderedSet orderedSet];
  struct ifaddrs *list = NULL;
  if (!getifaddrs(&list)) {
    for (struct ifaddrs *it = list; it; it = it->ifa_next) {
      if (!it->ifa_addr || it->ifa_addr->sa_family != AF_INET ||
          !(it->ifa_flags & IFF_UP))
        continue;
      struct in_addr addr = ((struct sockaddr_in *)it->ifa_addr)->sin_addr;
      uint32_t ip = ntohl(addr.s_addr);
      if ((ip >> 24) == 10 || (ip >> 20) == 0xac1 || (ip >> 16) == 0xc0a8) {
        char buf[INET_ADDRSTRLEN];
        if (inet_ntop(AF_INET, &addr, buf, sizeof(buf)))
          [out addObject:[NSString stringWithUTF8String:buf]];
      }
    }
    freeifaddrs(list);
  }
  return out.array;
}
static NSImage *mark(BOOL color) {
  NSString *path =
      [NSBundle.mainBundle pathForResource:color ? @"Bridge" : @"Menu"
                                    ofType:color ? @"icns" : @"png"];
  NSImage *img = [[NSImage alloc] initWithContentsOfFile:path];
  img.template = NO;
  return img;
}
static NSAlert *panel(NSString *title, NSString *detail) {
  [NSApp activateIgnoringOtherApps:YES];
  NSAlert *a = [NSAlert new];
  a.messageText = title;
  a.informativeText = detail ?: @"";
  a.icon = mark(YES);
  return a;
}
static void explain(NSString *title, NSString *detail) {
  NSAlert *a = panel(title, detail);
  [a addButtonWithTitle:@"好"];
  [a runModal];
}
static NSString *choose(NSString *title, NSString *detail, NSArray *values,
                        NSString *action) {
  if (!values.count) {
    explain(title, detail);
    return nil;
  }
  NSAlert *a = panel(title, detail);
  NSPopUpButton *p =
      [[NSPopUpButton alloc] initWithFrame:NSMakeRect(0, 0, 380, 30)
                                 pullsDown:NO];
  [p addItemsWithTitles:values];
  a.accessoryView = p;
  [a addButtonWithTitle:action];
  [a addButtonWithTitle:@"取消"];
  return [a runModal] == NSAlertFirstButtonReturn ? p.titleOfSelectedItem : nil;
}
// A fixed bundled executable receives separate arguments. No shell or received
// content is ever interpreted. Invitations and message text go through stdin.
static NSDictionary *invoke(NSArray *args, NSString *input) {
  NSTask *t = [NSTask new];
  t.executableURL = [NSURL fileURLWithPath:tool()];
  t.arguments = args;
  NSPipe *out = [NSPipe pipe], *in = [NSPipe pipe];
  t.standardOutput = out;
  t.standardInput = in;
  t.standardError = NSFileHandle.fileHandleWithNullDevice;
  if (![t launchAndReturnError:NULL])
    return @{@"error" : @"launch_failed"};
  if (input)
    [in.fileHandleForWriting
        writeData:[input dataUsingEncoding:NSUTF8StringEncoding]
            error:NULL];
  [in.fileHandleForWriting closeFile];
  NSData *data = [out.fileHandleForReading readDataToEndOfFile];
  [t waitUntilExit];
  id json = [NSJSONSerialization JSONObjectWithData:data options:0 error:NULL];
  return [json isKindOfClass:NSDictionary.class]
             ? json
             : @{@"error" : @"invalid_response"};
}

#import "Panel.h"
@interface BridgeApp
    : NSObject <NSApplicationDelegate, UNUserNotificationCenterDelegate>
@property(strong) NSStatusItem *bar;
@property(strong) NSTask *server;
@property(strong) NSTask *listener;
@property BOOL observeInbox;
@property int listenerTicks;
@property(strong) NSDictionary *identity;
@property(strong) NSMutableDictionary *prefs;
@property(copy) NSString *status;
@property(copy) NSString *permission;
@property(strong) dispatch_queue_t queue;
@property BOOL paused, polling, check, leaving;
@property int epoch, historyRequest;
@property BOOL loadingEdge;
@property(strong) Panel *panel;
@property(strong) NSMenu *quick;
@end

@implementation BridgeApp
#include "Actions.h"
- (NSString *)stateFile {
  return [root() stringByAppendingPathComponent:@"mac-desktop.plist"];
}
- (void)save {
  if (![self.prefs writeToURL:[NSURL fileURLWithPath:self.stateFile]
                        error:NULL])
    self.status = @"无法保存通知状态，请检查磁盘";
}
- (void)run:(NSArray *)args input:(NSString *)input then:(Result)done {
  dispatch_async(self.queue, ^{
    @autoreleasepool {
      NSDictionary *r = invoke(args, input);
      dispatch_async(dispatch_get_main_queue(), ^{
        done(r);
      });
    }
  });
}
- (void)request:(NSArray *)args input:(NSString *)input then:(Result)done {
  [self run:args
      input:input
       then:^(NSDictionary *r) {
         if (r[@"error"]) {
           [self feedback:describe(r[@"error"])];
           return;
         }
         done(r);
       }];
}
- (void)add:(NSMenu *)menu
      title:(NSString *)label
     symbol:(NSString *)symbol
     action:(SEL)action {
  NSMenuItem *i = [[NSMenuItem alloc] initWithTitle:label
                                             action:action
                                      keyEquivalent:@""];
  i.target = self;
  i.enabled = action != NULL;
  if (symbol)
    i.image = [NSImage imageWithSystemSymbolName:symbol
                        accessibilityDescription:label];
  [menu addItem:i];
}
- (void)render {
  NSMenu *menu = [NSMenu new];
  menu.autoenablesItems = NO;
  NSInteger n = [self.prefs[@"unread"] integerValue];
  self.bar.button.title =
      n ? [NSString stringWithFormat:@" %ld", (long)n] : @"";
  self.bar.button.toolTip =
      [NSString stringWithFormat:@"Pajama Bridge · %@", self.status];
  [self add:menu
       title:self.status ?: appTitle
      symbol:@"circle.fill"
      action:NULL];
  if (self.identity)
    [self add:menu
         title:[NSString stringWithFormat:@"%@   ·   %@",
                                          self.identity[@"name"],
                                          self.identity[@"address"]]
        symbol:nil
        action:NULL];
  [menu addItem:NSMenuItem.separatorItem];
  [self add:menu
       title:@"打开 Pajama Bridge"
      symbol:@"tray"
      action:@selector(show)];
  if (self.identity) {
    [self add:menu
         title:@"打开收件文件夹"
        symbol:@"folder"
        action:@selector(folder)];
    [self add:menu
         title:self.paused ? @"重新连接" : @"断开连接"
        symbol:@"power"
        action:@selector(toggle)];
    [self add:menu
         title:[self.prefs[@"muted"] boolValue] ? @"取消静音" : @"静音通知"
        symbol:@"bell.slash"
        action:@selector(mute)];
  }
  [self add:menu
       title:self.permission ?: @"启用系统通知…"
      symbol:@"bell"
      action:@selector(allow)];
  [menu addItem:NSMenuItem.separatorItem];
  [self add:menu title:@"退出 Pajama Bridge" symbol:nil action:@selector(quit)];
  menu.itemArray.lastObject.keyEquivalent = @"q";
  self.quick = menu;
}
- (void)applicationDidFinishLaunching:(NSNotification *)note {
  self.queue = dispatch_queue_create("studio.pajama.bridge.requests",
                                     DISPATCH_QUEUE_SERIAL);
  self.bar = [NSStatusBar.systemStatusBar
      statusItemWithLength:NSVariableStatusItemLength];
  NSImage *icon = mark(NO);
  icon.size = NSMakeSize(22, 22);
  self.panel = [Panel new];
  __weak BridgeApp *weak = self;
  self.panel.action = ^(int action) {
    [weak event:action];
  };
  [NSNotificationCenter.defaultCenter
      addObserverForName:@"BridgeAppearance"
                  object:nil
                   queue:NSOperationQueue.mainQueue
              usingBlock:^(NSNotification *note) {
                [weak paint];
              }];
  self.bar.button.target = self;
  self.bar.button.action = @selector(barClick);
  [self.bar.button
      sendActionOn:NSEventMaskLeftMouseUp | NSEventMaskRightMouseUp];
  self.bar.button.image = icon;
  self.bar.button.accessibilityLabel = @"Pajama Bridge";
  self.bar.button.imagePosition = NSImageLeft;
  self.status = @"正在读取设备…";
  [self render];
  self.check =
      [NSProcessInfo.processInfo.arguments containsObject:@"--ui-check"];
  if (self.check) {
    NSDictionary *r = invoke(@[ @"self-test" ], nil);
    [self paint];
    BOOL ok = self.panel.fields[@102] && self.bar.button.image &&
              self.quick.numberOfItems >= 5 && [r[@"ok"] boolValue];
    printf("{\"menu\":%ld,\"icon\":true,\"loopback\":%s}\n",
           (long)self.quick.numberOfItems, ok ? "true" : "false");
    fflush(stdout);
    exit(ok ? 0 : 1);
  }
  self.observeInbox = YES;
  UNUserNotificationCenter.currentNotificationCenter.delegate = self;
  [self permissions];
  [self run:@[ @"whoami" ]
      input:nil
       then:^(NSDictionary *r) {
         if (r[@"error"]) {
           self.status = [r[@"error"] isEqual:@"not_configured"]
                             ? @"尚未配置"
                             : describe(r[@"error"]);
           [self render];
           if (![NSProcessInfo.processInfo.arguments
                   containsObject:@"--background"])
             [self show];
         } else
           [self connect:r fresh:NO];
       }];
  [NSTimer scheduledTimerWithTimeInterval:4
                                  repeats:YES
                                    block:^(NSTimer *t) {
                                      // Recover even if a lost link stalls the helper.
                                      if (!self.listener || ++self.listenerTicks >= 5) {
                                        [self stopListening];
                                        [self poll];
                                      }
                                    }];
}
- (void)connect:(NSDictionary *)v fresh:(BOOL)fresh {
  [self stopListening];
  self.epoch++;
  self.identity = v;
  self.paused = NO;
  self.prefs =
      [[NSDictionary
          dictionaryWithContentsOfURL:[NSURL fileURLWithPath:self.stateFile]
                                error:NULL] mutableCopy]
          ?: [NSMutableDictionary dictionary];
  if (fresh) {
    self.prefs[@"after"] = @0;
    [self save];
  }
  self.status = @"正在连接…";
  [self render];
  if ([v[@"host"] boolValue] && !self.server.running) {
    NSTask *s = [NSTask new];
    s.executableURL = [NSURL fileURLWithPath:tool()];
    s.arguments = @[ @"serve" ];
    s.standardError = s.standardOutput = NSFileHandle.fileHandleWithNullDevice;
    if ([s launchAndReturnError:NULL])
      self.server = s;
  }
  dispatch_after(dispatch_time(DISPATCH_TIME_NOW, 400 * NSEC_PER_MSEC),
                 dispatch_get_main_queue(), ^{
                   [self poll];
                 });
  if (fresh) {
    [self feedback:@"设备已配置。可在「设备」管理邀请和通知。"];
    [self display:4];
  } else if (self.panel.window.visible)
    [self display:1];
}
- (void)stopOwned {
  if (self.server.running) {
    [self.server terminate];
    [self.server waitUntilExit];
  }
  self.server = nil;
}
- (void)toggle {
  if (self.paused) {
    [self connect:self.identity fresh:NO];
    return;
  }
  if (self.server.running) {
    NSAlert *a = panel(@"断开并停止本机信箱？",
                       @"其他设备将暂时无法投递，重新连接后可以补发。");
    [a addButtonWithTitle:@"断开"];
    [a addButtonWithTitle:@"取消"];
    if ([a runModal] != NSAlertFirstButtonReturn)
      return;
  }
  [self stopListening];
  self.paused = YES;
  self.epoch++;
  [self stopOwned];
  self.status = @"已断开 · 保留设备身份";
  if (self.panel.window.visible)
    [self paint];
  [self render];
}
- (void)quit {
  [NSApp terminate:nil];
}
- (void)applicationWillTerminate:(NSNotification *)note {
  self.leaving = YES;
  [self stopListening];
  [self stopOwned];
}
- (void)permissions {
  [UNUserNotificationCenter.currentNotificationCenter
      getNotificationSettingsWithCompletionHandler:^(
          UNNotificationSettings *s) {
        dispatch_async(dispatch_get_main_queue(), ^{
          self.permission =
              s.authorizationStatus == UNAuthorizationStatusDenied
                  ? @"通知已关闭 · 查看设置…"
              : s.authorizationStatus == UNAuthorizationStatusAuthorized
                  ? @"系统通知已允许…"
                  : @"启用系统通知…";
          [self render];
        });
      }];
}
- (void)allow {
  [UNUserNotificationCenter.currentNotificationCenter
      requestAuthorizationWithOptions:UNAuthorizationOptionAlert |
                                      UNAuthorizationOptionSound
                    completionHandler:^(BOOL granted, NSError *err) {
                      dispatch_async(dispatch_get_main_queue(), ^{
                        [self permissions];
                        explain(granted ? @"系统通知已允许" : @"系统通知不可用",
                                @"可在「系统设置 → 通知 → Pajama "
                                @"Bridge」查看权限。专注模式可能隐藏横幅，菜单"
                                @"栏仍会显示未读数。");
                      });
                    }];
}
- (void)mute {
  self.prefs[@"muted"] = @(![self.prefs[@"muted"] boolValue]);
  [self save];
  [self render];
}
// Wait outside the action queue. The helper only signals a change. The
// regular inbox read owns batching, cursor persistence and notifications.
- (void)stopListening {
  NSTask *t = self.listener;
  self.listener = nil;
  if (t.running)
    [t terminate];
}
- (void)listen {
  NSNumber *after = self.prefs[@"after"];
  if (!self.observeInbox || self.listener || self.paused || self.leaving || !after)
    return;
  NSTask *t = [NSTask new];
  t.executableURL = [NSURL fileURLWithPath:tool()];
  t.arguments = @[ @"wait", @"--after", after.stringValue, @"--limit", @"1",
                   @"--timeout", @"15" ];
  t.standardInput = t.standardOutput = t.standardError =
      NSFileHandle.fileHandleWithNullDevice;
  __weak BridgeApp *weak = self;
  t.terminationHandler = ^(NSTask *done) {
    // Allow adjacent records in a burst to share one notification.
    dispatch_after(dispatch_time(DISPATCH_TIME_NOW, 60 * NSEC_PER_MSEC),
                   dispatch_get_main_queue(), ^{
                     BridgeApp *app = weak;
                     if (app.listener != done)
                       return;
                     app.listener = nil;
                     // A failed helper falls back to the reconnect timer.
                     if (done.terminationStatus == 0)
                       [app poll];
                   });
  };
  if ([t launchAndReturnError:NULL]) {
    self.listenerTicks = 0;
    self.listener = t;
  }
}
- (void)poll {
  if (!self.identity || self.paused || self.polling || self.leaving)
    return;
  self.polling = YES;
  int epoch = self.epoch;
  BOOL initial = !self.prefs[@"after"];
  NSArray *args = initial ? @[ @"inbox", @"--latest", @"--limit", @"1" ] : @[
    @"inbox", @"--after", [self.prefs[@"after"] stringValue], @"--limit", @"100"
  ];
  [self run:args
      input:nil
       then:^(NSDictionary *r) {
         self.polling = NO;
         if (self.epoch != epoch)
           return;
         if (r[@"error"]) {
           self.status = [r[@"error"] isEqual:@"not_configured"]
                             ? @"尚未配置"
                             : describe(r[@"error"]);
           [self render];
           return;
         }
         BOOL newlyConnected = ![self.status isEqual:@"已连接"];
         self.status = @"已连接";
         NSArray *rows = r[@"messages"];
         if (initial || rows.count) {
           self.prefs[@"after"] = r[@"next"];
           if (!initial)
             self.prefs[@"unread"] =
                 @([self.prefs[@"unread"] integerValue] + rows.count);
           [self save];
           if (!initial)
             [self feedback:@""];
           if (!initial && ![self.prefs[@"muted"] boolValue])
             [self notify:rows];
         }
         if (self.panel.window.visible &&
             (rows.count || newlyConnected || self.panel.page == 1))
           [self reloadPanel];
         if (newlyConnected && self.panel.window.visible)
           [self paint];
         [self render];
         [self listen];
       }];
}
- (void)notify:(NSArray *)rows {
  NSDictionary *last = rows.lastObject;
  UNMutableNotificationContent *content = [UNMutableNotificationContent new];
  content.title = appTitle;
  content.body =
      rows.count > 1
          ? [NSString stringWithFormat:@"收到 %lu 条新记录，点击查看收件箱",
                                       (unsigned long)rows.count]
          : [NSString
                stringWithFormat:@"%@ 发来%@", last[@"from"],
                                 last[@"file"] ? @"一个文件" : @"一条消息"];
  content.sound = UNNotificationSound.defaultSound;
  content.threadIdentifier = @"bridge-inbox";
  content.userInfo = @{@"seq" : last[@"seq"]};
  UNNotificationRequest *request =
      [UNNotificationRequest requestWithIdentifier:[last[@"seq"] stringValue]
                                           content:content
                                           trigger:nil];
  [UNUserNotificationCenter.currentNotificationCenter
      addNotificationRequest:request
       withCompletionHandler:^(NSError *e) {
         if (e)
           dispatch_async(dispatch_get_main_queue(), ^{
             self.permission = @"通知未派发 · 查看设置…";
             [self render];
           });
       }];
}
- (void)userNotificationCenter:(UNUserNotificationCenter *)c
       willPresentNotification:(UNNotification *)n
         withCompletionHandler:
             (void (^)(UNNotificationPresentationOptions))done {
  done(UNNotificationPresentationOptionBanner |
       UNNotificationPresentationOptionList |
       UNNotificationPresentationOptionSound);
}
- (void)userNotificationCenter:(UNUserNotificationCenter *)c
    didReceiveNotificationResponse:(UNNotificationResponse *)r
             withCompletionHandler:(void (^)(void))done {
  dispatch_async(dispatch_get_main_queue(), ^{
    [self openMessage:r.notification.request.content.userInfo[@"seq"]];
  });
  done();
}
@end

int main(int argc, const char **argv) {
  @autoreleasepool {
    [NSApplication sharedApplication];
    BridgeApp *app = [BridgeApp new];
    NSApp.delegate = app;
    [NSApp setActivationPolicy:NSApplicationActivationPolicyAccessory];
    [NSApp run];
    return 0;
  }
}
