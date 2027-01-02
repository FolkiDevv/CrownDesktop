// One-shot capture from a worker. Completion handlers own their results, never
// Rust pointers. A late reply after a timeout cannot call the consumer.
#import <ScreenCaptureKit/ScreenCaptureKit.h>
#import <CoreGraphics/CoreGraphics.h>
#import <unistd.h>

static bool waitForReply(dispatch_semaphore_t ready) {
    return dispatch_semaphore_wait(ready, dispatch_time(DISPATCH_TIME_NOW, 15 * NSEC_PER_SEC)) == 0;
}

typedef bool (*Consume)(void *, size_t, size_t, const uint8_t *);

static bool captureDisplay(SCDisplay *display, NSArray<SCRunningApplication *> *excluded,
                           void *context, Consume consume) API_AVAILABLE(macos(14.0)) {
    SCContentFilter *filter = [[SCContentFilter alloc] initWithDisplay:display
                                               excludingApplications:excluded exceptingWindows:@[]];
    SCStreamConfiguration *config = [SCStreamConfiguration new];
    config.showsCursor = NO;
    config.width = CGDisplayPixelsWide(display.displayID);
    config.height = CGDisplayPixelsHigh(display.displayID);
    if (!config.width || !config.height || config.width > 16384 ||
        config.height > 16384 || config.width * config.height > 24 * 1024 * 1024) return false;

    dispatch_semaphore_t ready = dispatch_semaphore_create(0);
    __block NSMutableData *gray = nil;
    [SCScreenshotManager captureImageWithFilter:filter configuration:config
        completionHandler:^(CGImageRef image, NSError *error) {
            if (image && !error) {
                size_t w = config.width, h = config.height;
                NSMutableData *data = [NSMutableData dataWithLength:w * h];
                CGColorSpaceRef space = CGColorSpaceCreateDeviceGray();
                CGContextRef bitmap = CGBitmapContextCreate(data.mutableBytes, w, h, 8, w, space, (CGBitmapInfo)kCGImageAlphaNone);
                CGColorSpaceRelease(space);
                if (bitmap) {
                    CGContextDrawImage(bitmap, CGRectMake(0, 0, w, h), image);
                    CGContextRelease(bitmap);
                    gray = data;
                }
            }
            dispatch_semaphore_signal(ready);
        }];
    if (!waitForReply(ready) || !gray) return false;
    return consume(context, config.width, config.height, gray.bytes);
}

bool crown_scan_displays(void *context, bool (*active)(void *), Consume consume) {
    @autoreleasepool {
        if (@available(macOS 14.0, *)) {
            if (!active(context)) return false;
            dispatch_semaphore_t ready = dispatch_semaphore_create(0);
            __block SCShareableContent *content = nil;
            [SCShareableContent getShareableContentExcludingDesktopWindows:NO onScreenWindowsOnly:YES
                completionHandler:^(SCShareableContent *result, NSError *error) {
                    if (!error) content = result;
                    dispatch_semaphore_signal(ready);
                }];
            if (!waitForReply(ready) || !content) return false;
            NSMutableArray *excluded = [NSMutableArray array];
            for (SCRunningApplication *app in content.applications) {
                if (app.processID == getpid()) [excluded addObject:app];
            }
            if (!excluded.count) return false;
            bool captured = false;
            for (SCDisplay *display in content.displays) {
                @autoreleasepool {
                    if (!active(context)) break;
                    if (captureDisplay(display, excluded, context, consume)) captured = true;
                }
            }
            return captured;
        }
        return false;
    }
}
