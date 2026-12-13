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
  return [NSString
      stringWithFormat:@"%@  (%@)",
                       m[code] ?: @"操作未完成，请检查输入和本机磁盘", code];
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
static NSString *ask(NSString *title, NSString *detail, NSString *initial,
                     BOOL secure) {
  NSAlert *a = panel(title, detail);
  NSTextField *input = secure ? [NSSecureTextField new] : [NSTextField new];
  input.frame = NSMakeRect(0, 0, 380, 28);
  input.stringValue = initial;
  a.accessoryView = input;
  [a addButtonWithTitle:@"继续"];
  [a addButtonWithTitle:@"取消"];
  a.window.initialFirstResponder = input;
  return [a runModal] == NSAlertFirstButtonReturn ? input.stringValue : nil;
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

@interface BridgeApp
    : NSObject <NSApplicationDelegate, UNUserNotificationCenterDelegate>
@property(strong) NSStatusItem *bar;
@property(strong) NSTask *server;
@property(strong) NSDictionary *identity;
@property(strong) NSMutableDictionary *prefs;
@property(copy) NSString *status;
@property(copy) NSString *permission;
@property(strong) dispatch_queue_t queue;
@property BOOL paused, polling, check, leaving;
@property int epoch;
@end

@implementation BridgeApp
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
           explain(@"未能完成", describe(r[@"error"]));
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
  if (!self.identity) {
    [self add:menu
         title:@"创建 Mac 信箱…"
        symbol:@"network"
        action:@selector(setup)];
    [self add:menu title:@"用邀请加入…" symbol:@"link" action:@selector(join)];
  } else {
    if (!self.paused) {
      [self add:menu
           title:n ? [NSString stringWithFormat:@"收件箱 · %ld 条未读", (long)n]
                   : @"收件箱与历史…"
          symbol:@"tray"
          action:@selector(history)];
      [self add:menu
           title:@"发送消息…"
          symbol:@"paperplane"
          action:@selector(message)];
      [self add:menu
           title:@"发送文件…"
          symbol:@"paperclip"
          action:@selector(file)];
      [self add:menu
           title:@"保存收到的附件…"
          symbol:@"square.and.arrow.down"
          action:@selector(receive)];
      [self add:menu
           title:@"补发本机队列"
          symbol:@"arrow.triangle.2.circlepath"
          action:@selector(sync)];
    }
    [self add:menu
         title:@"打开收件文件夹"
        symbol:@"folder"
        action:@selector(folder)];
    [menu addItem:NSMenuItem.separatorItem];
    if (!self.paused) {
      if ([self.identity[@"host"] boolValue])
        [self add:menu
             title:@"生成一次性邀请…"
            symbol:@"person.badge.plus"
            action:@selector(invite)];
      [self add:menu
           title:@"可信设备…"
          symbol:@"laptopcomputer.and.iphone"
          action:@selector(devices)];
    }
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
  self.bar.menu = menu;
}
- (void)applicationDidFinishLaunching:(NSNotification *)note {
  self.queue = dispatch_queue_create("studio.pajama.bridge.requests",
                                     DISPATCH_QUEUE_SERIAL);
  self.bar = [NSStatusBar.systemStatusBar
      statusItemWithLength:NSVariableStatusItemLength];
  NSImage *icon = mark(NO);
  icon.size = NSMakeSize(22, 22);
  self.bar.button.image = icon;
  self.bar.button.accessibilityLabel = @"Pajama Bridge";
  self.bar.button.imagePosition = NSImageLeft;
  self.status = @"正在读取设备…";
  [self render];
  self.check =
      [NSProcessInfo.processInfo.arguments containsObject:@"--ui-check"];
  if (self.check) {
    NSDictionary *r = invoke(@[ @"self-test" ], nil);
    BOOL ok = self.bar.button.image && self.bar.menu.numberOfItems >= 5 &&
              [r[@"ok"] boolValue];
    printf("{\"menu\":%ld,\"icon\":true,\"loopback\":%s}\n",
           (long)self.bar.menu.numberOfItems, ok ? "true" : "false");
    fflush(stdout);
    exit(ok ? 0 : 1);
  }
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

         } else
           [self connect:r fresh:NO];
       }];
  [NSTimer scheduledTimerWithTimeInterval:4
                                  repeats:YES
                                    block:^(NSTimer *t) {
                                      [self poll];
                                    }];
}
- (void)setup {
  NSString *ip = choose(@"选择 Mac 的可信局域网地址",
                        @"仅在选择的地址监听 TCP 47821。建议在路由器为这台 Mac "
                        @"保留地址。没有可选项时请检查 Wi-Fi 或网线。",
                        addresses(), @"启动信箱");
  if (ip)
    [self request:@[
      @"init", @"--listen", [ip stringByAppendingString:@":47821"]
    ]
            input:nil
             then:^(NSDictionary *v) {
               [self connect:v fresh:YES];
             }];
}
- (void)join {
  NSString *code =
      ask(@"加入已有信箱",
          @"请通过可信渠道取得完整的 pb1/… 邀请。仅粘贴邀请内容。", @"", YES);
  if (code)
    [self request:@[ @"pair" ]
            input:code
             then:^(NSDictionary *v) {
               [self connect:v fresh:YES];
             }];
}
- (void)connect:(NSDictionary *)v fresh:(BOOL)fresh {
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
  if (fresh)
    explain(@"设备已配置", @"可通过菜单栏桥形图标发送消息、管理邀请。选择「启用"
                           @"系统通知」可接收新消息提示。");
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
  self.paused = YES;
  self.epoch++;
  [self stopOwned];
  self.status = @"已断开 · 保留设备身份";
  [self render];
}
- (void)quit {
  [NSApp terminate:nil];
}
- (void)applicationWillTerminate:(NSNotification *)note {
  self.leaving = YES;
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
         self.status = @"已连接";
         NSArray *rows = r[@"messages"];
         if (initial || rows.count) {
           self.prefs[@"after"] = r[@"next"];
           if (!initial)
             self.prefs[@"unread"] =
                 @([self.prefs[@"unread"] integerValue] + rows.count);
           [self save];
           if (!initial && ![self.prefs[@"muted"] boolValue])
             [self notify:rows];
         }
         [self render];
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
    if (!self.paused)
      [self history];
    else
      explain(@"已断开", @"重新连接后查看收件箱。");
  });
  done();
}
- (void)invite {
  NSString *name =
      ask(@"生成一次性邀请",
          @"为新设备选择唯一名称。邀请 10 分钟内有效，重复生成会使上一份失效。",
          @"win", NO);
  if (!name)
    return;
  [self
      request:@[ @"invite", @"--name", name ]
        input:nil
         then:^(NSDictionary *r) {
           NSAlert *a = panel(
               @"仅交给可信设备",
               @"在另一端粘贴下方整段邀请。请勿放入聊天、日志或公开链接。");
           NSTextField *v = [NSTextField wrappingLabelWithString:r[@"invite"]];
           v.selectable = YES;
           v.frame = NSMakeRect(0, 0, 390, 108);
           v.font = [NSFont monospacedSystemFontOfSize:12
                                                weight:NSFontWeightRegular];
           a.accessoryView = v;
           [a addButtonWithTitle:@"复制邀请"];
           [a addButtonWithTitle:@"关闭"];
           if ([a runModal] == NSAlertFirstButtonReturn) {
             [NSPasteboard.generalPasteboard clearContents];
             [NSPasteboard.generalPasteboard setString:r[@"invite"]
                                               forType:NSPasteboardTypeString];
           }
         }];
}
- (void)members:(void (^)(NSArray *, NSString *))done {
  [self
      request:@[ @"devices" ]
        input:nil
         then:^(NSDictionary *r) {
           NSMutableArray *names = [NSMutableArray array],
                          *labels = [NSMutableArray array];
           for (NSDictionary *d in r[@"devices"]) {
             NSString *name = d[@"name"];
             BOOL selfDevice = [name isEqual:self.identity[@"name"]],
                  gone = [d[@"revoked"] boolValue];
             if (!selfDevice && !gone)
               [names addObject:name];
             [labels
                 addObject:[name
                               stringByAppendingString:gone ? @"   已撤销"
                                                       : selfDevice ? @"   本机"
                                                       : [d[@"admin"] boolValue]
                                                           ? @"   主机"
                                                           : @"   已配对"]];
           }
           done(names, [labels componentsJoinedByString:@"\n"]);
         }];
}
- (void)devices {
  [self members:^(NSArray *names, NSString *labels) {
    if (![self.identity[@"host"] boolValue] || !names.count) {
      explain(@"可信设备", labels);
      return;
    }
    NSString *target = choose(@"可信设备", labels, names, @"撤销所选设备…");
    if (!target)
      return;
    NSAlert *a =
        panel([@"确认撤销 " stringByAppendingString:target],
              @"撤销后该身份和名称不可恢复。已下载的内容仍保留在对方设备上。");
    [a addButtonWithTitle:@"取消"];
    [a addButtonWithTitle:@"确认撤销"];
    if ([a runModal] == NSAlertSecondButtonReturn)
      [self request:@[ @"revoke", @"--name", target ]
              input:nil
               then:^(NSDictionary *r) {
                 explain(@"已撤销", target);
               }];
  }];
}
- (void)send:(BOOL)file {
  [self members:^(NSArray *names, NSString *labels) {
    NSString *to = choose(@"选择接收者",
                          names.count ? @"选择已配对的设备或 Agent。"
                                      : @"尚无接收者，请先配对。",
                          names, @"继续");
    if (!to)
      return;
    NSString *body = nil, *path = nil;
    if (file) {
      NSOpenPanel *picker = NSOpenPanel.openPanel;
      picker.canChooseDirectories = NO;
      picker.prompt = @"发送文件";
      if ([picker runModal] != NSModalResponseOK)
        return;
      path = picker.URL.path;
    } else {
      body = ask([@"发送给 " stringByAppendingString:to],
                 @"输入消息后按继续发送。", @"", NO);
      if (!body)
        return;
    }
    NSArray *args = @[
      file ? @"send-file" : @"send", @"--to", to, file ? @"--path" : @"--text",
      file ? path : @"-", @"--id", NSUUID.UUID.UUIDString
    ];
    self.status = @"正在投递…";
    [self render];
    [self run:args
        input:body
         then:^(NSDictionary *r) {
           if ([@[ @"network_error", @"bad_response", @"busy" ]
                   containsObject:r[@"error"] ?: @""]) {
             NSAlert *a = panel(@"尚未确认投递",
                                @"可以把本次内容暂存在本机。恢复连接后选择「补"
                                @"发本机队列」使用相同 ID 重试。");
             [a addButtonWithTitle:@"本机排队"];
             [a addButtonWithTitle:@"取消"];
             if ([a runModal] == NSAlertFirstButtonReturn)
               [self request:[args arrayByAddingObject:@"--queue"]
                       input:body
                        then:^(NSDictionary *x) {
                          explain(@"已在本机排队", @"恢复后请补发。");
                        }];
           } else if (r[@"error"])
             explain(@"投递失败", describe(r[@"error"]));
           else
             explain(@"已投递至信箱",
                     [NSString
                         stringWithFormat:@"%@  ·  #%@\n接收方上线后可以查看。",
                                          to, r[@"seq"]]);
         }];
  }];
}
- (void)message {
  [self send:NO];
}
- (void)file {
  [self send:YES];
}
- (void)sync {
  [self request:@[ @"sync" ]
          input:nil
           then:^(NSDictionary *r) {
             explain(
                 @"补发完成",
                 [NSString stringWithFormat:@"已确认 %lu 条。",
                                            (unsigned long)[r[@"sent"] count]]);
           }];
}
- (BOOL)prepareFolder {
  if ([NSFileManager.defaultManager
                createDirectoryAtPath:download()
          withIntermediateDirectories:YES
                           attributes:@{NSFilePosixPermissions : @0700}
                                error:NULL])
    return YES;
  explain(@"无法创建收件文件夹", download());
  return NO;
}
- (void)folder {
  if ([self prepareFolder])
    [NSWorkspace.sharedWorkspace openURL:[NSURL fileURLWithPath:download()
                                                    isDirectory:YES]];
}
- (void)receive {
  [self request:@[ @"inbox", @"--latest", @"--limit", @"100" ]
          input:nil
           then:^(NSDictionary *r) {
             NSMutableDictionary *files = [NSMutableDictionary dictionary];
             NSMutableArray *items = [NSMutableArray array];
             for (NSDictionary *m in [r[@"messages"] reverseObjectEnumerator])
               if (m[@"file"]) {
                 NSString *title = [NSString
                     stringWithFormat:@"#%@   %@   ·   %@   (%@ B)", m[@"seq"],
                                      m[@"from"], m[@"file"], m[@"size"]];
                 files[title] = [m[@"seq"] stringValue];
                 [items addObject:title];
               }
             NSString *s =
                 choose(@"保存附件",
                        items.count ? @"从最近 100 条收件中选择。保存时核对 "
                                      @"SHA-256，不覆盖同名文件。"
                                    : @"最近 100 条收件中尚无附件。",
                        items, @"保存");
             if (!s || ![self prepareFolder])
               return;
             [self request:@[ @"get", @"--seq", files[s], @"--dir", download() ]
                     input:nil
                      then:^(NSDictionary *m) {
                        explain(@"已校验并保存",
                                [download()
                                    stringByAppendingPathComponent:m[@"file"]]);
                      }];
           }];
}
- (void)history {
  [self
      request:@[ @"history", @"--latest", @"--limit", @"50" ]
        input:nil
         then:^(NSDictionary *r) {
           NSMutableAttributedString *body = [NSMutableAttributedString new];
           for (NSDictionary *m in [r[@"messages"] reverseObjectEnumerator]) {
             NSString *heading =
                 [NSString stringWithFormat:@"#%@   %@ → %@      %@ UTC\n",
                                            m[@"seq"], m[@"from"], m[@"to"],
                                            [m[@"at"] substringToIndex:16]];
             NSString *line =
                 m[@"file"]
                     ? [NSString stringWithFormat:@"附件    %@   ·   %@ B",
                                                  m[@"file"], m[@"size"]]
                     : m[@"text"];
             [body
                 appendAttributedString:
                     [[NSAttributedString alloc]
                         initWithString:heading
                             attributes:@{
                               NSFontAttributeName : [NSFont
                                   monospacedSystemFontOfSize:11
                                                       weight:
                                                           NSFontWeightMedium],
                               NSForegroundColorAttributeName :
                                   NSColor.secondaryLabelColor
                             }]];
             [body appendAttributedString:
                       [[NSAttributedString alloc]
                           initWithString:[line stringByAppendingString:@"\n\n"]
                               attributes:@{
                                 NSFontAttributeName :
                                     [NSFont systemFontOfSize:14],
                                 NSForegroundColorAttributeName :
                                     NSColor.labelColor
                               }]];
           }
           self.prefs[@"unread"] = @0;
           [self save];
           [self render];
           NSAlert *a =
               panel(@"收件箱与历史",
                     body.length ? @"最近 50 条，最新在上。附件需单独保存。"
                                 : @"还没有消息。");
           NSScrollView *view = [NSTextView scrollableTextView];
           view.frame = NSMakeRect(0, 0, 510, 350);
           NSTextView *tv = view.documentView;
           tv.editable = NO;
           tv.textContainerInset = NSMakeSize(12, 12);
           [tv.textStorage setAttributedString:body];
           a.accessoryView = view;
           [a addButtonWithTitle:@"完成"];
           [a addButtonWithTitle:@"保存附件…"];
           [a addButtonWithTitle:@"发消息…"];
           NSInteger choice = [a runModal];
           if (choice == NSAlertSecondButtonReturn)
             [self receive];
           if (choice == NSAlertThirdButtonReturn)
             [self message];
         }];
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
