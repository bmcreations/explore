// Pressing: a synthesised UITouch through -[UIApplication sendEvent:], which is
// the path a real touch takes once it reaches the app.
#import "Explore.h"
#import <dlfcn.h>
#import <mach/mach_time.h>

typedef struct __IOHIDEvent *IOHIDEventRef;
typedef IOHIDEventRef (*MakeHand)(CFAllocatorRef, uint64_t, uint32_t, uint32_t, uint32_t, uint32_t, uint32_t,
                                  double, double, double, double, double, Boolean, Boolean, uint32_t);
typedef IOHIDEventRef (*MakeFinger)(CFAllocatorRef, uint64_t, uint32_t, uint32_t, uint32_t, double, double, double,
                                    double, double, double, double, double, double, double, Boolean, Boolean, uint32_t);
static MakeHand makeHand;
static MakeFinger makeFinger;
static void (*append)(IOHIDEventRef, IOHIDEventRef, uint32_t);
static void (*setInt)(IOHIDEventRef, uint32_t, int);

@interface UITouch (Explore)
- (void)setWindow:(UIWindow *)w;
- (void)setView:(UIView *)v;
- (void)setTapCount:(NSUInteger)n;
- (void)setPhase:(UITouchPhase)p;
- (void)setTimestamp:(NSTimeInterval)t;
- (void)_setLocationInWindow:(CGPoint)p resetPrevious:(BOOL)r;
- (void)_setIsTapToClick:(BOOL)b;
- (void)_setIsFirstTouchForView:(BOOL)b;
- (void)setGestureView:(UIView *)v;
- (void)_setHidEvent:(IOHIDEventRef)e;
@end
@interface UIEvent (Explore)
- (void)_clearTouches;
- (void)_addTouch:(UITouch *)t forDelayedDelivery:(BOOL)d;
- (void)_setHIDEvent:(IOHIDEventRef)e;
@end
@interface UIApplication (Explore)
- (UIEvent *)_touchesEvent;
@end

BOOL touchReady(NSMutableArray<NSString *> *missing) {
    void *io = dlopen("/System/Library/Frameworks/IOKit.framework/IOKit", RTLD_NOW) ?: RTLD_DEFAULT;
    makeHand = (MakeHand)dlsym(io, "IOHIDEventCreateDigitizerEvent");
    makeFinger = (MakeFinger)dlsym(io, "IOHIDEventCreateDigitizerFingerEventWithQuality");
    append = dlsym(io, "IOHIDEventAppendEvent");
    setInt = dlsym(io, "IOHIDEventSetIntegerValue");
    if (!makeHand || !makeFinger || !append || !setInt) [missing addObject:@"IOHIDEvent"];
    for (NSString *s in @[ @"setWindow:", @"setView:", @"setTapCount:", @"setPhase:", @"setTimestamp:",
                           @"_setLocationInWindow:resetPrevious:" ])
        if (![UITouch instancesRespondToSelector:NSSelectorFromString(s)]) [missing addObject:[@"UITouch " stringByAppendingString:s]];
    if (![UIApplication instancesRespondToSelector:@selector(_touchesEvent)]) [missing addObject:@"UIApplication _touchesEvent"];
    else {
        UIEvent *e = [UIApplication.sharedApplication _touchesEvent];
        for (NSString *s in @[ @"_clearTouches", @"_addTouch:forDelayedDelivery:", @"_setHIDEvent:" ])
            if (![e respondsToSelector:NSSelectorFromString(s)]) [missing addObject:[@"UIEvent " stringByAppendingString:s]];
    }
    return !missing.count;
}

static IOHIDEventRef hidEvent(CGPoint p, BOOL down) {
    uint64_t ts = mach_absolute_time();
    uint32_t builtIn = (11 << 16) + 25;
    IOHIDEventRef hand = makeHand(NULL, ts, 3 /* hand */, 0, 0, 1 << 1 /* touch */, 0, 0, 0, 0, 0, 0, 0, down, 0);
    setInt(hand, builtIn, 1);
    IOHIDEventRef f = makeFinger(NULL, ts, 1, 2, (1 << 0) | (1 << 1), p.x, p.y, 0, 0, 0, 5, 5, 1, 1, 1, down, down, 0);
    setInt(f, builtIn, 1);
    append(hand, f, 0);
    CFRelease(f);
    return hand;
}

static void sendTouch(UITouch *t, CGPoint p, UITouchPhase phase) {
    t.phase = phase;
    t.timestamp = NSProcessInfo.processInfo.systemUptime;
    IOHIDEventRef h = hidEvent(p, phase != UITouchPhaseEnded);
    if ([t respondsToSelector:@selector(_setHidEvent:)]) [t _setHidEvent:h];
    UIEvent *e = [UIApplication.sharedApplication _touchesEvent];
    [e _clearTouches];
    [e _setHIDEvent:h];
    [e _addTouch:t forDelayedDelivery:NO];
    [UIApplication.sharedApplication sendEvent:e];
    CFRelease(h);
}

static void tap(UIWindow *w, CGPoint p) {
    UITouch *t = [UITouch new];
    [t setWindow:w];
    [t setTapCount:1];
    [t _setLocationInWindow:p resetPrevious:YES];
    UIView *v = [w hitTest:p withEvent:nil];
    [t setView:v];
    if ([t respondsToSelector:@selector(_setIsTapToClick:)]) [t _setIsTapToClick:NO];
    if ([t respondsToSelector:@selector(_setIsFirstTouchForView:)]) [t _setIsFirstTouchForView:YES];
    if ([t respondsToSelector:@selector(setGestureView:)]) [t setGestureView:v];
    sendTouch(t, p, UITouchPhaseBegan);
    sendTouch(t, p, UITouchPhaseEnded);
}

void press(Act *a, void (^done)(void)) {
    if ([a.kind isEqualToString:@"scroll"]) {
        UIScrollView *v = (UIScrollView *)a.view;
        CGFloat end = v.contentSize.height + v.adjustedContentInset.bottom - v.bounds.size.height;
        [v setContentOffset:CGPointMake(v.contentOffset.x, MIN(end, v.contentOffset.y + v.bounds.size.height * .7)) animated:NO];
    } else if (a.element) {
        // SwiftUI runs the element's action; one that has none gets a touch.
        if (![a.element accessibilityActivate]) tap(a.window, a.point);
    } else if ([a.view isKindOfClass:UISwitch.class]) {
        UISwitch *s = (UISwitch *)a.view;
        [s setOn:!s.on animated:NO];
        [s sendActionsForControlEvents:UIControlEventValueChanged];
    } else {
        tap(a.window, a.point);
    }
    done();
}

// goToRoot closes everything presented and pops every navigation stack.
void goToRoot(void) {
    for (UIWindow *w in appWindows()) {
        UIViewController *r = w.rootViewController;
        [w endEditing:YES];
        if (r.presentedViewController) [r dismissViewControllerAnimated:NO completion:nil];
        NSMutableArray *queue = [NSMutableArray arrayWithObjects:r, nil];
        while (queue.count) {
            UIViewController *v = queue.lastObject;
            [queue removeLastObject];
            if ([v isKindOfClass:UINavigationController.class]) [(UINavigationController *)v popToRootViewControllerAnimated:NO];
            [queue addObjectsFromArray:v.childViewControllers];
        }
    }
}
