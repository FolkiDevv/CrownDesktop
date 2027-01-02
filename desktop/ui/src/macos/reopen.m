#import <AppKit/AppKit.h>
#import <CoreServices/CoreServices.h>

@interface CrownReopen : NSObject
@property(nonatomic, assign) void (*show)(void);
@end

@implementation CrownReopen
- (void)reopen:(NSAppleEventDescriptor *)event reply:(NSAppleEventDescriptor *)reply {
    self.show();
}
@end

// Own only the reopen event in CrownUI. Keep the receiver for the life of the app.
void crown_register_reopen(void (*show)(void)) {
    dispatch_async(dispatch_get_main_queue(), ^{
        static CrownReopen *receiver;
        receiver = [CrownReopen new];
        receiver.show = show;
        [NSAppleEventManager.sharedAppleEventManager
            setEventHandler:receiver andSelector:@selector(reopen:reply:)
            forEventClass:kCoreEventClass andEventID:kAEReopenApplication];
    });
}

bool crown_reduce_motion(void) {
    return NSWorkspace.sharedWorkspace.accessibilityDisplayShouldReduceMotion;
}

// Read the same language preference for Finder launches with no POSIX locale.
int crown_prefers_russian(void) {
    @autoreleasepool {
        NSString *identifier = NSLocale.preferredLanguages.firstObject;
        if (!identifier.length) return 0;
        NSString *language = [NSLocale componentsFromLocaleIdentifier:identifier][NSLocaleLanguageCode];
        return [language.lowercaseString isEqualToString:@"ru"];
    }
}

typedef struct { double x, y, width, height; } CrownRect;

// The view excludes the title bar. Both measurements use the window's current
// screen, including negative origins on secondary displays.
bool crown_client_bounds(void *rawView, CrownRect *client, CrownRect *frame, CrownRect *work) {
    NSView *view = (__bridge NSView *)rawView;
    NSWindow *window = view.window;
    NSScreen *screen = window.screen;
    if (!screen || window.isMiniaturized) return false;
    NSRect content = [window convertRectToScreen:[view convertRect:view.bounds toView:nil]];
    NSRect outer = window.frame;
    NSRect usable = (window.styleMask & NSWindowStyleMaskFullScreen) ? outer : screen.visibleFrame;
    *frame = (CrownRect){ NSMinX(outer), NSMinY(outer), NSWidth(outer), NSHeight(outer) };
    *client = (CrownRect){ NSMinX(content), NSMinY(content), NSWidth(content), NSHeight(content) };
    *work = (CrownRect){ NSMinX(usable), NSMinY(usable), NSWidth(usable), NSHeight(usable) };
    return true;
}

// The UI thread lends us the existing winit view for this call only.
void crown_raise_window(void *rawView) {
    NSView *view = (__bridge NSView *)rawView;
    NSWindow *window = view.window;
    if (!window || window.attachedSheet || NSApp.modalWindow) return;

    if (window.isMiniaturized) [window deminiaturize:nil];
    if (!window.isVisible || window.attachedSheet || NSApp.modalWindow) return;

    [window makeKeyAndOrderFront:nil];
    if (@available(macOS 14.0, *)) {
        [NSApp activate];
    } else {
        [NSRunningApplication.currentApplication activateWithOptions:0];
    }
}
