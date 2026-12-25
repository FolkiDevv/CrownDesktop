// Read on-screen window geometry only. Do not fetch window names or pixels.
#import <Foundation/Foundation.h>
#import <CoreGraphics/CoreGraphics.h>

static int visible(int pid) {
    @autoreleasepool {
        NSArray *items = CFBridgingRelease(CGWindowListCopyWindowInfo(
            kCGWindowListOptionOnScreenOnly | kCGWindowListExcludeDesktopElements, kCGNullWindowID));
        for (NSDictionary *item in items) {
            if ([item[(id)kCGWindowOwnerPID] intValue] != pid ||
                [item[(id)kCGWindowLayer] intValue] != 0) continue;
            CGRect frame;
            if (CGRectMakeWithDictionaryRepresentation(
                    (__bridge CFDictionaryRef)item[(id)kCGWindowBounds], &frame)
                && frame.size.width >= 300 && frame.size.height >= 200) return 1;
        }
        return 0;
    }
}

int main(void) {
    int pid;
    while (scanf("%d", &pid) == 1) {
        printf("%d\n", visible(pid));
        fflush(stdout);
    }
    return 0;
}
