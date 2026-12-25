// Linked into a separate test build only. Inspect our own views on AppKit's main thread.
#import <AppKit/AppKit.h>

static NSStatusBarButton *findButton(NSView *view) {
    if ([view isKindOfClass:NSStatusBarButton.class]) return (NSStatusBarButton *)view;
    for (NSView *child in view.subviews) {
        NSStatusBarButton *button = findButton(child);
        if (button) return button;
    }
    return nil;
}

static void mark(const char *tag) {
    int shown = 0, icons = 0;
    for (NSWindow *window in NSApp.windows) {
        if (window.visible && window.frame.size.width > 300 && window.frame.size.height > 200)
            shown++;
        if (findButton(window.contentView)) icons++;
    }
    fprintf(stderr, "probe %s main=%d policy=%ld windows=%d icons=%d\n",
            tag, NSThread.isMainThread, (long)NSApp.activationPolicy, shown, icons);
}

static int action = 0;
static void checkMenu(NSNotification *note) {
    NSMenu *menu = note.object;
    if (![menu isKindOfClass:NSMenu.class]) return;
    if (menu.numberOfItems < 4 || ![[menu itemAtIndex:0].title containsString:@"Crown"]) return;
    NSMenu *choices = [menu itemAtIndex:2].submenu;
    if (choices.numberOfItems < 2) {
        fprintf(stderr, "probe missing submenu\n");
        [menu cancelTracking];
        return;
    }
    fprintf(stderr, "probe menu %d main=%d server=%s mode=%s\n",
            action, NSThread.isMainThread, [choices itemAtIndex:0].title.UTF8String,
            [choices itemAtIndex:1].title.UTF8String);
    int index = action++;
    [NSRunLoop.mainRunLoop performInModes:@[NSEventTrackingRunLoopMode] block:^{
        [menu cancelTracking];
        dispatch_async(dispatch_get_main_queue(), ^{
            if (index < 2) [choices performActionForItemAtIndex:index];
            else [menu performActionForItemAtIndex:(index == 2 ? 0 : 3)];
        });
    }];
}

static void openMenu(void) {
    for (NSWindow *window in NSApp.windows) {
        NSStatusBarButton *button = findButton(window.contentView);
        if (!button) continue;
        // tray-icon handles the mouse on a child view. Slint uses the button itself.
        NSView *target = [window.contentView hitTest:
            NSMakePoint(NSMidX(window.contentView.bounds), NSMidY(window.contentView.bounds))];
        fprintf(stderr, "probe hit=%s\n", object_getClassName(target));
        if (target && [target isDescendantOf:button] && target != button) {
            NSEvent *event = [NSEvent mouseEventWithType:NSEventTypeLeftMouseDown
                 location:NSMakePoint(NSMidX(button.bounds), NSMidY(button.bounds))
                 modifierFlags:0 timestamp:NSProcessInfo.processInfo.systemUptime
                 windowNumber:window.windowNumber context:nil eventNumber:1 clickCount:1 pressure:1.0];
            [target mouseDown:event];
        } else {
            [button performClick:nil];
        }
        return;
    }
    fprintf(stderr, "probe status button unavailable\n");
}

__attribute__((constructor))
static void install(void) {
    if (!getenv("CROWN_LAB_APPKIT")) return;
    dispatch_async(dispatch_get_main_queue(), ^{
        [NSNotificationCenter.defaultCenter addObserverForName:NSMenuDidBeginTrackingNotification
            object:nil queue:nil usingBlock:^(NSNotification *event) { checkMenu(event); }];
        for (int step = 1; step <= 9; step++) {
            dispatch_after(dispatch_time(DISPATCH_TIME_NOW, step * NSEC_PER_SEC),
                           dispatch_get_main_queue(), ^{
                if (step == 1) mark("tray");
                if (step == 3) mark("reopen");
                if (step == 5) mark("hidden");
                if (step >= 5 && step <= 7) openMenu();
                if (step == 9) {
                    mark("restored");
                    openMenu();
                }
            });
        }
    });
}
