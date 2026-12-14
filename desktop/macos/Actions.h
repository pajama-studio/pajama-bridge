// Methods on BridgeApp. The shared panel only hands out numeric commands.
// Peer names, file URLs and local consent remain in the platform adapter.
- (void)paint {
  Panel *p = self.panel;
  p.status =
      self.identity
          ? [NSString stringWithFormat:@"%@   ·   %@    /    %@", self.status,
                                       self.identity[@"name"],
                                       self.identity[@"address"]]
          : self.status;
  int flags = (self.identity ? 1 : 0) | (self.paused ? 2 : 0) |
              ([self.identity[@"host"] boolValue] ? 8 : 0) |
              ([self.prefs[@"muted"] boolValue] ? 16 : 0) |
              ([self.status isEqual:@"已连接"] ? 64 : 0);
  [p draw:flags unread:[self.prefs[@"unread"] intValue]];
}
- (void)feedback:(NSString *)text {
  self.panel.feedback = text;
  NSTextField *v = (id)self.panel.fields[@116];
  if (v) {
    [v setStringValue:text];
    v.frame = NSMakeRect(26, 483, 548, 20);
  }
}
- (void)display:(int)page {
  if (self.panel.page == 5 && page != 5)
    self.panel.invite = nil;
  self.panel.page = page;
  [self paint];
  [NSApp activateIgnoringOtherApps:YES];
  [self.panel.window makeKeyAndOrderFront:nil];
}
- (void)show {
  [self display:1];
  [self reloadPanel];
}
- (void)applicationDidBecomeActive:(NSNotification *)note {
  [self.panel.window makeKeyWindow];
}
- (BOOL)applicationShouldHandleReopen:(NSApplication *)sender
                    hasVisibleWindows:(BOOL)flag {
  [self show];
  return YES;
}
- (void)barClick {
  if (NSApp.currentEvent.type == NSEventTypeRightMouseUp ||
      NSApp.currentEvent.modifierFlags & NSEventModifierFlagControl) {
    self.bar.menu = self.quick;
    [self.bar.button performClick:nil];
    self.bar.menu = nil;
  } else
    [self show];
}
- (void)reloadPanel {
  if (!self.identity || self.paused)
    return;
  int epoch = self.epoch;
  [self run:@[ @"devices" ]
      input:nil
       then:^(NSDictionary *r) {
         if (self.epoch != epoch || r[@"error"])
           return;
         NSMutableArray *names = [NSMutableArray array],
                        *labels = [NSMutableArray array];
         for (NSDictionary *d in r[@"devices"]) {
           BOOL own = [self.identity[@"name"] isEqual:d[@"name"]],
                gone = [d[@"revoked"] boolValue];
           if (!own && !gone)
             [names addObject:d[@"name"]];
           [labels
               addObject:[NSString stringWithFormat:@"%@    %@", d[@"name"],
                                                    own    ? @"本机"
                                                    : gone ? @"已撤销"
                                                    : [d[@"admin"] boolValue]
                                                        ? @"主机"
                                                        : @"已配对"]];
         }
         self.panel.peers = names;
         self.panel.members = [labels componentsJoinedByString:@"\n"];
         if (self.panel.page == 4)
           [self paint];
       }];
  [self loadHistory:HistoryLatest];
}
- (void)loadHistory:(int)load {
  if (self.paused || !self.identity || (load && self.loadingEdge))
    return;
  BridgeHistory *h = self.panel.history;
  int epoch = self.epoch, request = self.historyRequest;
  NSMutableArray *args = [@[ @"history", @"--limit", @(HistoryBatch).stringValue ] mutableCopy];
  if (load == HistoryLatest)
    [args addObject:@"--latest"];
  else {
    self.loadingEdge = YES;
    BOOL older = load == HistoryOlder;
    NSDictionary *edge = older ? h.rows.lastObject : h.rows.firstObject;
    [args addObjectsFromArray:@[ older ? @"--before" : @"--after", [edge[@"seq"] stringValue] ]];
  }
  [self run:args input:nil then:^(NSDictionary *r) {
    if (self.historyRequest != request)
      return;
    if (load)
      self.loadingEdge = NO;
    if (self.epoch != epoch)
      return;
    if (r[@"error"]) {
      [self feedback:describe(r[@"error"])];
      return;
    }
    NSArray *list = [r[@"messages"] reverseObjectEnumerator].allObjects;
    BOOL changed = [h merge:list load:load];
    if (self.panel.page == 1 && ((changed && !load) ||
        self.panel.unread != [self.prefs[@"unread"] intValue]))
      [self paint];
  }];
}
- (void)jumpToLatest {
  self.historyRequest++;
  self.loadingEdge = NO;
  [self.panel.history jumpToLatest];
}
- (void)markRead {
  self.prefs[@"unread"] = @0;
  [self save];
  [self render];
}
- (void)openMessage:(NSNumber *)seq {
  if (!self.identity || self.paused) {
    [self show];
    return;
  }
  [self request:@[
    @"history", @"--after", [@(seq.unsignedLongLongValue - 1) stringValue],
    @"--limit", @"1"
  ]
          input:nil
           then:^(NSDictionary *r) {
             NSDictionary *m = [r[@"messages"] firstObject];
             if ([m[@"seq"] isEqual:seq]) {
               [self feedback:@""];
               self.panel.selected = m;
               [self markRead];
               [self display:6];
             } else
               [self show];
           }];
}
- (void)compose:(BOOL)file {
  Panel *p = self.panel;
  NSString *to = [(NSPopUpButton *)p.fields[@104] titleOfSelectedItem];
  if (!to.length) {
    [self feedback:@"请先在「设备」中配对一个接收者。"];
    return;
  }
  NSString *path = nil, *body = nil;
  if (file) {
    NSOpenPanel *picker = NSOpenPanel.openPanel;
    picker.canChooseDirectories = NO;
    picker.prompt = @"发送文件";
    if ([picker runModal] != NSModalResponseOK)
      return;
    path = picker.URL.path;
  } else
    body = [(NSTextView *)p.fields[@106] string];
  NSArray *args = @[
    file ? @"send-file" : @"send", @"--to", to, file ? @"--path" : @"--text",
    file ? path : @"-", @"--id", NSUUID.UUID.UUIDString
  ];
  [self feedback:@"正在投递…"];
  [self run:args
      input:body
       then:^(NSDictionary *r) {
         if ([@[ @"network_error", @"bad_response", @"busy" ]
                 containsObject:r[@"error"] ?: @""]) {
           [self
               request:[args arrayByAddingObject:@"--queue"]
                 input:body
                  then:^(NSDictionary *queued) {
                    [self feedback:
                              @"已暂存在本机，恢复后请在「设备」里补发队列。"];
                    [self display:1];
                  }];
         } else if (r[@"error"])
           [self feedback:describe(r[@"error"])];
         else {
           [self feedback:[NSString
                              stringWithFormat:@"已投递至 %@ 的信箱   ·   #%@",
                                               to, r[@"seq"]]];
           [self jumpToLatest];
           [self show];
         }
       }];
}
- (BOOL)prepareFolder {
  if ([NSFileManager.defaultManager createDirectoryAtPath:download()
                              withIntermediateDirectories:YES
                                               attributes:@{
                                                 NSFilePosixPermissions : @0700
                                               }
                                                    error:NULL])
    return YES;
  [self feedback:@"无法创建收件文件夹。请检查目录权限。"];
  return NO;
}
- (void)folder {
  if ([self prepareFolder])
    [NSWorkspace.sharedWorkspace openURL:[NSURL fileURLWithPath:download()
                                                    isDirectory:YES]];
}
- (void)event:(int)idx {
  Panel *p = self.panel;
  if (idx == HistoryOlder || idx == HistoryNewer) {
    [self loadHistory:idx];
    return;
  }
  [self feedback:@""];
  if (idx == 105)
    [self markRead];
  if (idx == 140)
    p.replyTo = [self.identity[@"name"] isEqual:p.selected[@"from"]]
                    ? p.selected[@"to"]
                    : p.selected[@"from"];
  if (idx == 130)
    p.addresses = addresses();
  int next = pb_route(p.page, idx);
  if (next != p.page || idx == 120) {
    [self display:next];
    if (next == 4 || next == 1)
      [self reloadPanel];
    return;
  }
  switch (idx) {
  case 103:
    if (!self.identity) {
      NSString *invite = [(NSTextField *)p.fields[@102] stringValue];
      [self request:@[ @"pair" ]
              input:invite
               then:^(NSDictionary *v) {
                 [self connect:v fresh:YES];
               }];
    } else {
      [self toggle];
      [self paint];
    }
    break;
  case 107:
  case 108:
    [self compose:idx == 108];
    break;
  case 110: {
    if (!p.selected[@"file"] || ![self prepareFolder])
      return;
    [self request:@[
      @"get", @"--seq", [p.selected[@"seq"] stringValue], @"--dir", download()
    ]
            input:nil
             then:^(NSDictionary *r) {
               [self feedback:@"校验通过，文件已保存到收件文件夹。"];
             }];
    break;
  }
  case 111:
    [self folder];
    break;
  case 112:
    [self mute];
    [self paint];
    break;
  case 113: {
    [self request:@[ @"sync" ]
            input:nil
             then:^(NSDictionary *r) {
               [self feedback:@"已完成队列补发。"];
               [self reloadPanel];
             }];
    break;
  }
  case 114:
    [self quit];
    break;
  case 117:
    [self markRead];
    [self reloadPanel];
    [self paint];
    break;
  case 123:
    [self jumpToLatest];
    [self loadHistory:HistoryLatest];
    break;
  case 132: {
    NSString *target =
        choose(@"撤销设备", @"已撤销的设备将无法继续收发，名称不可再次使用。",
               p.peers, @"撤销所选设备");
    if (target)
      [self request:@[ @"revoke", @"--name", target ]
              input:nil
               then:^(NSDictionary *r) {
                 [self feedback:@"设备已撤销。"];
                 [self reloadPanel];
               }];
    break;
  }
  case 133:
    [self allow];
    break;
  case 135: {
    NSString *name = [(NSTextField *)p.fields[@134] stringValue];
    [self
        request:@[ @"invite", @"--name", name ]
          input:nil
           then:^(NSDictionary *r) {
             if (p.page == 5) {
               p.invite = r[@"invite"];
               [self paint];
               [self feedback:@"请通过可信渠道传递邀请，不要放在聊天记录中。"];
             }
           }];
    break;
  }
  case 137:
    if (!p.invite.length) {
      [self feedback:@"请先生成邀请。"];
      break;
    }
    [NSPasteboard.generalPasteboard clearContents];
    [NSPasteboard.generalPasteboard setString:p.invite
                                      forType:NSPasteboardTypeString];
    [self feedback:@"已复制一次性邀请。"];
    break;
  case 142: {
    NSString *ip = [(NSPopUpButton *)p.fields[@141] titleOfSelectedItem];
    if (!ip.length) {
      [self feedback:@"当前没有可选的私网地址，请检查网络。"];
      break;
    }
    [self request:@[
      @"init", @"--listen", [ip stringByAppendingString:@":47821"]
    ]
            input:nil
             then:^(NSDictionary *v) {
               [self connect:v fresh:YES];
             }];
    break;
  }
  }
}
