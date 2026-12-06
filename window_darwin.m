#import <Cocoa/Cocoa.h>
#import <WebKit/WebKit.h>

@interface AIXIMWindowController : NSObject <NSApplicationDelegate, NSWindowDelegate, WKNavigationDelegate>
@property(nonatomic,strong) NSURL *initialURL;
@property(nonatomic,strong) NSWindow *window;
@end

@implementation AIXIMWindowController
- (void)applicationDidFinishLaunching:(NSNotification *)notification {
    NSWindowStyleMask style = NSWindowStyleMaskTitled | NSWindowStyleMaskClosable |
        NSWindowStyleMaskMiniaturizable | NSWindowStyleMaskResizable;
    self.window = [[NSWindow alloc] initWithContentRect:NSMakeRect(0,0,640,580)
        styleMask:style backing:NSBackingStoreBuffered defer:NO];
    self.window.title = @"正在打开配置工具…";
    self.window.minSize = NSMakeSize(410,400);
    self.window.delegate = self;
    self.window.releasedWhenClosed = NO;
    WKWebViewConfiguration *config = [[WKWebViewConfiguration alloc] init];
    config.websiteDataStore = [WKWebsiteDataStore nonPersistentDataStore];
    WKWebView *view = [[WKWebView alloc] initWithFrame:self.window.contentView.bounds configuration:config];
    view.navigationDelegate = self;
    view.autoresizingMask = NSViewWidthSizable | NSViewHeightSizable;
    self.window.contentView = view;
    [view loadRequest:[NSURLRequest requestWithURL:self.initialURL]];
    [self.window center];
    [self.window makeKeyAndOrderFront:nil];
    [NSApp activateIgnoringOtherApps:YES];
}
- (void)webView:(WKWebView *)view didFinishNavigation:(WKNavigation *)navigation {
    if (view.title.length) self.window.title = view.title;
}
- (void)webView:(WKWebView *)view didFailProvisionalNavigation:(WKNavigation *)navigation withError:(NSError *)error {
    if (error.code == NSURLErrorCancelled) return;
    self.window.title = @"无法打开本机配置窗口";
    NSAlert *alert = [[NSAlert alloc] init];
    alert.messageText = self.window.title;
    alert.informativeText = @"请关闭此窗口并重新打开 AIXIM 配置工具。";
    [alert beginSheetModalForWindow:self.window completionHandler:nil];
}
- (void)webView:(WKWebView *)view decidePolicyForNavigationAction:(WKNavigationAction *)action decisionHandler:(void (^)(WKNavigationActionPolicy))handler {
    NSURL *u = action.request.URL;
    BOOL local = [self.initialURL.scheme isEqualToString:u.scheme] &&
        [self.initialURL.host isEqualToString:u.host] && [self.initialURL.port isEqualToNumber:u.port];
    handler(local ? WKNavigationActionPolicyAllow : WKNavigationActionPolicyCancel);
}
- (void)windowWillClose:(NSNotification *)notification {
    [NSApp stop:nil];
    [NSApp postEvent:[NSEvent otherEventWithType:NSEventTypeApplicationDefined location:NSZeroPoint modifierFlags:0 timestamp:0 windowNumber:0 context:nil subtype:0 data1:0 data2:0] atStart:NO];
}
@end

static void addEditItem(NSMenu *menu, NSString *title, SEL command, NSString *key) {
    [menu addItemWithTitle:title action:command keyEquivalent:key];
}

void aiximShowWindow(const char *url) {
    @autoreleasepool {
        NSApplication *app = [NSApplication sharedApplication];
        [app setActivationPolicy:NSApplicationActivationPolicyRegular];
        NSMenu *bar = [[NSMenu alloc] init];
        NSMenuItem *appItem = [bar addItemWithTitle:@"" action:NULL keyEquivalent:@""];
        NSMenu *appMenu = [[NSMenu alloc] initWithTitle:@"AIXIM"];
        [appMenu addItemWithTitle:@"退出配置工具" action:@selector(performClose:) keyEquivalent:@"q"];
        appItem.submenu = appMenu;
        NSMenuItem *editItem = [bar addItemWithTitle:@"编辑" action:NULL keyEquivalent:@""];
        NSMenu *edit = [[NSMenu alloc] initWithTitle:@"编辑"];
        addEditItem(edit,@"撤销",@selector(undo:),@"z");
        addEditItem(edit,@"剪切",@selector(cut:),@"x");
        addEditItem(edit,@"复制",@selector(copy:),@"c");
        addEditItem(edit,@"粘贴",@selector(paste:),@"v");
        addEditItem(edit,@"全选",@selector(selectAll:),@"a");
        editItem.submenu = edit;
        app.mainMenu = bar;
        __attribute__((objc_precise_lifetime)) AIXIMWindowController *delegate = [AIXIMWindowController new];
        delegate.initialURL = [NSURL URLWithString:[NSString stringWithUTF8String:url]];
        app.delegate = delegate;
        [app run];
    }
}

void aiximShowError(const char *message) {
    @autoreleasepool {
        [NSApplication sharedApplication];
        NSAlert *a = [[NSAlert alloc] init];
        a.messageText = @"AIXIM 配置工具"; a.informativeText = [NSString stringWithUTF8String:message];
        [a runModal];
    }
}

int aiximCodexIsRunning(void) {
    @autoreleasepool {
        return [NSRunningApplication runningApplicationsWithBundleIdentifier:@"com.openai.codex"].count > 0;
    }
}
