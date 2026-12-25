#import <Foundation/Foundation.h>
#import <CoreServices/CoreServices.h>

@interface LabReopen : NSObject
@property(nonatomic, assign) void (*show)(void);
@end

@implementation LabReopen
- (void)reopen:(NSAppleEventDescriptor *)event reply:(NSAppleEventDescriptor *)reply {
    self.show();
}
@end

// Own only the reopen event in this test app. Keep the receiver for the life of the app.
void lab_register_reopen(void (*show)(void)) {
    dispatch_async(dispatch_get_main_queue(), ^{
        static LabReopen *receiver;
        receiver = [LabReopen new];
        receiver.show = show;
        [NSAppleEventManager.sharedAppleEventManager
            setEventHandler:receiver andSelector:@selector(reopen:reply:)
            forEventClass:kCoreEventClass andEventID:kAEReopenApplication];
    });
}
