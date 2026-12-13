// The native layer maps nodes emitted by Rust to AppKit's accessible controls.
extern void pb_draw(int, int, int, int, int, int,
                    void (*)(int, int, int, int, int, int, unsigned, unsigned,
                             const unichar *));
extern int pb_route(int, int);

static NSColor *tone(unsigned c) {
  return [NSColor colorWithSRGBRed:((c >> 16) & 255) / 255.0
                             green:((c >> 8) & 255) / 255.0
                              blue:(c & 255) / 255.0
                             alpha:1];
}
@interface BridgeCanvas : NSView
@end
@implementation BridgeCanvas
- (BOOL)isFlipped {
  return YES;
}
- (void)viewDidChangeEffectiveAppearance {
  [super viewDidChangeEffectiveAppearance];
  if (self.window.visible)
    [NSNotificationCenter.defaultCenter postNotificationName:@"BridgeAppearance"
                                                      object:self];
}
@end
@interface BridgeButton : NSButton
@property(strong) NSColor *surface;
@end
@implementation BridgeButton
- (void)drawRect:(NSRect)dirtyRect {
  [(self.highlighted ? NSColor.controlAccentColor : self.surface) setFill];
  [[NSBezierPath bezierPathWithRoundedRect:self.bounds xRadius:10
                                   yRadius:10] fill];
  [super drawRect:dirtyRect];
}
@end
@interface Panel : NSObject
@property(strong) NSWindow *window;
@property(strong) NSMutableDictionary<NSNumber *, NSView *> *fields;
@property(copy) NSArray *rows, *peers, *addresses;
@property(copy) NSString *feedback, *status, *members, *invite, *replyTo;
@property(strong) NSDictionary *selected;
@property int page, offset;
@property(copy) void (^action)(int);
- (void)draw:(int)flags unread:(int)unread;
@end

static NSString *heading(NSDictionary *m) {
  NSString *at = m[@"at"];
  NSString *stamp =
      at.length > 16
          ? [[at substringToIndex:16] stringByReplacingOccurrencesOfString:@"T"
                                                                withString:@" "]
          : @"";
  return [NSString stringWithFormat:@"%@  →  %@     ·     %@ UTC     ·     #%@",
                                    m[@"from"], m[@"to"], stamp, m[@"seq"]];
}
static NSString *content(NSDictionary *m) {
  return m[@"file"]?[NSString stringWithFormat:@"文件   %@     (%@ B)",m[@"file"],m[@"size"]]:m[@"text"]?:@"";
}
static __weak Panel *current;
static void emitNode(int idx, int kind, int x, int y, int w, int h, unsigned fg,
                     unsigned bg, const unichar *raw) {
  Panel *p = current;
  NSRect rect = NSMakeRect(x, y, w, h);
  int len = 0;
  while (raw[len])
    len++;
  NSString *label = [[NSString alloc] initWithCharacters:raw length:len];
  if (idx == 101)
    label = p.status;
  if (idx == 115)
    label = p.members;
  if (idx == 116)
    label = p.feedback;
  if (idx == 136)
    label = p.invite;
  if (idx == 138)
    label = heading(p.selected);
  if (idx == 139)
    label = content(p.selected);
  if (idx == 132)
    label = @"撤销设备…";
  if (!label)
    label = @"";
  NSView *view = nil;
  NSFont *font = [NSFont systemFontOfSize:14 weight:NSFontWeightMedium];
  switch (kind) {
  case 0: {
    NSView *fill = [[NSView alloc] initWithFrame:rect];
    fill.wantsLayer = YES;
    fill.layer.backgroundColor = tone(bg).CGColor;
    fill.layer.cornerRadius = idx < 0 ? 0 : MIN(16, h / 2.0);
    view = fill;
    break;
  }
  case 5: {
    NSImageView *v = [[NSImageView alloc] initWithFrame:rect];
    v.image = mark(YES);
    v.imageScaling = NSImageScaleProportionallyUpOrDown;
    view = v;
    break;
  }
  case 1:
  case 2:
  case 12: {
    NSTextField *v = [NSTextField labelWithString:label];
    v.textColor = tone(fg);
    v.font = [NSFont
        systemFontOfSize:kind == 2    ? 24
                         : kind == 12 ? 19
                                      : 13
                  weight:kind == 1 ? NSFontWeightRegular : NSFontWeightBold];
    v.lineBreakMode = NSLineBreakByTruncatingTail;
    CGFloat height = v.intrinsicContentSize.height;
    v.frame = NSMakeRect(x, y + floor((h - height) / 2), w, height);
    view = v;
    break;
  }
  case 6: {
    NSTextField *v = idx == 102 ? [NSSecureTextField new] : [NSTextField new];
    v.frame = rect;
    v.bordered = NO;
    v.drawsBackground = NO;
    v.textColor = tone(fg);
    v.font = font;
    v.placeholderString = label;
    v.focusRingType = NSFocusRingTypeDefault;
    view = v;
    break;
  }
  case 7: {
    NSPopUpButton *v = [[NSPopUpButton alloc] initWithFrame:rect pullsDown:NO];
    [v addItemsWithTitles:(idx == 141 ? p.addresses : p.peers) ?: @[]];
    if (idx == 104 && p.replyTo)
      [v selectItemWithTitle:p.replyTo];
    view = v;
    break;
  }
  case 8:
  case 9: {
    NSScrollView *s = [NSTextView scrollableTextView];
    s.frame = rect;
    s.borderType = NSNoBorder;
    s.wantsLayer = YES;
    s.layer.cornerRadius = 10;
    NSTextView *v = s.documentView;
    v.editable = kind == 8;
    v.richText = NO;
    v.automaticQuoteSubstitutionEnabled = NO;
    v.automaticDashSubstitutionEnabled = NO;
    v.backgroundColor = tone(bg);
    v.textColor = tone(fg);
    v.font = [NSFont systemFontOfSize:14];
    v.textContainerInset = NSMakeSize(9, 9);
    v.string = kind == 8 ? @"" : label;
    [p.fields setObject:v forKey:@(idx)];
    view = s;
    break;
  }
  default: {
    BridgeButton *b = [[BridgeButton alloc] initWithFrame:rect];
    b.bordered = NO;
    b.bezelStyle = NSBezelStyleRegularSquare;
    b.surface = tone(bg);
    b.target = p;
    b.action = @selector(pressed:);
    b.tag = idx;
    b.focusRingType = NSFocusRingTypeExterior;
    if (kind == 10) {
      NSDictionary *m = p.rows[p.offset + idx - 200];
      NSString *text = [content(m) stringByReplacingOccurrencesOfString:@"\n"
                                                             withString:@" "];
      NSMutableParagraphStyle *style = [NSMutableParagraphStyle new];
      style.alignment = NSTextAlignmentLeft;
      style.headIndent = 15;
      style.firstLineHeadIndent = 15;
      style.paragraphSpacing = 3;
      style.lineBreakMode = NSLineBreakByTruncatingTail;
      NSMutableAttributedString *title = [[NSMutableAttributedString alloc]
          initWithString:[heading(m) stringByAppendingString:@"\n"]
              attributes:@{
                NSParagraphStyleAttributeName : style,
                NSForegroundColorAttributeName : NSColor.secondaryLabelColor,
                NSFontAttributeName :
                    [NSFont systemFontOfSize:12 weight:NSFontWeightMedium]
              }];
      [title appendAttributedString:[[NSAttributedString alloc]
                                        initWithString:text
                                            attributes:@{
                                              NSParagraphStyleAttributeName :
                                                  style,
                                              NSForegroundColorAttributeName :
                                                  tone(fg),
                                              NSFontAttributeName : font
                                            }]];
      b.cell.wraps = YES;
      b.alignment = NSTextAlignmentLeft;
      b.attributedTitle = title;
    } else {
      b.attributedTitle = [[NSAttributedString alloc]
          initWithString:label
              attributes:@{
                NSForegroundColorAttributeName : tone(fg),
                NSFontAttributeName :
                    [NSFont systemFontOfSize:14
                                      weight:kind == 4 ? NSFontWeightSemibold
                                                       : NSFontWeightMedium]
              }];
    }
    view = b;
  }
  }
  if (idx > 0 && kind != 8 && kind != 9)
    p.fields[@(idx)] = view;
  [p.window.contentView addSubview:view];
}

@implementation Panel
- (instancetype)init {
  if ((self = [super init])) {
    _page = 1;
    _window =
        [[NSWindow alloc] initWithContentRect:NSMakeRect(0, 0, 600, 544)
                                    styleMask:NSWindowStyleMaskTitled |
                                              NSWindowStyleMaskClosable |
                                              NSWindowStyleMaskMiniaturizable
                                      backing:NSBackingStoreBuffered
                                        defer:NO];
    _window.releasedWhenClosed = NO;
    _window.title = @"Pajama Bridge";
    _window.contentView =
        [[BridgeCanvas alloc] initWithFrame:NSMakeRect(0, 0, 600, 544)];
    [_window center];
  }
  return self;
}
- (void)pressed:(NSButton *)b {
  self.action((int)b.tag);
}
- (void)draw:(int)flags unread:(int)unread {
  NSString *draft = [(NSTextView *)self.fields[@106] string];
  NSString *recipient =
      [(NSPopUpButton *)self.fields[@104] titleOfSelectedItem];
  NSString *name = [(NSTextField *)self.fields[@134] stringValue];
  self.fields = [NSMutableDictionary dictionary];
  [self.window.contentView setSubviews:@[]];
  BOOL dark =
      [[self.window.effectiveAppearance bestMatchFromAppearancesWithNames:@[
        NSAppearanceNameAqua, NSAppearanceNameDarkAqua
      ]] isEqualToString:NSAppearanceNameDarkAqua];
  if (self.offset >= self.rows.count)
    self.offset = 0;
  current = self;
  pb_draw(flags | 4 | (dark ? 32 : 0), self.page, unread, (int)self.rows.count,
          self.offset, self.selected[@"file"] != nil, emitNode);
  current = nil;
  if (draft)
    [(NSTextView *)self.fields[@106] setString:draft];
  if (name)
    [(NSTextField *)self.fields[@134] setStringValue:name];
  if (recipient)
    [(NSPopUpButton *)self.fields[@104] selectItemWithTitle:recipient];
  [self.window recalculateKeyViewLoop];
  NSView *first = self.fields[@102] ?: self.fields[@134] ?: self.fields[@106];
  if (first)
    [self.window makeFirstResponder:first];
}
@end
