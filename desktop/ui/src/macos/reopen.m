#import <Foundation/Foundation.h>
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
