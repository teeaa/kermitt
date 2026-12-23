#import <Foundation/Foundation.h>

extern void screenLockChanged(_Bool locked);

@interface KermittScreenLockObserver : NSObject
@end

@implementation KermittScreenLockObserver
- (void)locked:(NSNotification *)note {
	screenLockChanged(true);
}
- (void)unlocked:(NSNotification *)note {
	screenLockChanged(false);
}
@end

void observeScreenLock(void) {
	static KermittScreenLockObserver *observer;
	observer = [[KermittScreenLockObserver alloc] init];
	NSDistributedNotificationCenter *center = [NSDistributedNotificationCenter defaultCenter];
	// Without DeliverImmediately, macOS holds notifications back until the app is active again
	[center addObserver:observer selector:@selector(locked:) name:@"com.apple.screenIsLocked" object:nil suspensionBehavior:NSNotificationSuspensionBehaviorDeliverImmediately];
	[center addObserver:observer selector:@selector(unlocked:) name:@"com.apple.screenIsUnlocked" object:nil suspensionBehavior:NSNotificationSuspensionBehaviorDeliverImmediately];
}
