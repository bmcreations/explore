// The loop: wait for the app to be still, report it, do what the answer says.
// It runs when the main run loop is about to sleep, so nothing the app has
// queued is ever overtaken.
#import "Explore.h"
#import <dlfcn.h>
#import <mach/mach_time.h>

static const double kQuietMs = 10;      // unchanged for this long, over two looks
static const double kFastQuietMs = 4;   // in fast mode, where a frame doesn't wait for the display
static const double kUnlaidMs = 30;     // and this long when a layout is due: a push may start in it
static const double kLookShare = 4;     // the app gets this many times what the last look took,
static const double kFastLookShare = 8; // or this many in fast mode,
static const double kLookGapMs = 10;    // up to this
static const double kGiveUpMs = 1500;   // report a screen that never holds still
static const double kFirstMs = 20000;   // longer for the first screen to appear
static const double kInactiveMs = 300;  // another process covers the app

static BOOL gFast, gDrawn, gWaiting, gDone, gFirst = YES, gUnlaid;
static NSString *gResult = @"ok";
static NSArray *gProblems;
static Snap *gShown;                    // the last one reported
static CFRunLoopTimerRef gTimer;
static double gActed, gChanged, gLooked, gLookTook, gInactiveSince, gPatience = kInactiveMs;
static uint64_t gLast;
static int gStable;

double nowMs(void) {
    static mach_timebase_info_data_t tb;
    if (!tb.denom) mach_timebase_info(&tb);
    return (double)mach_absolute_time() * tb.numer / tb.denom / 1e6;
}
void onMain(void (^b)(void)) {
    CFRunLoopPerformBlock(CFRunLoopGetMain(), kCFRunLoopCommonModes, b);
    CFRunLoopWakeUp(CFRunLoopGetMain());
}
static void lookAgain(double ms) { CFRunLoopTimerSetNextFireDate(gTimer, CFAbsoluteTimeGetCurrent() + ms / 1000); }

static void startWaiting(void) {
    gActed = gChanged = nowMs();
    gLast = 0, gStable = 0, gInactiveSince = 0;
    gWaiting = YES;
    lookAgain(1);
}

static double finite_(double d) { return isfinite(d) ? round(d * 10) / 10 : 0; }

static void report(Snap *s, BOOL active, BOOL timeout) {
    gWaiting = NO;
    gFirst = NO;
    gPatience = kInactiveMs;
    gShown = s;
    NSMutableArray *controls = [NSMutableArray array];
    for (Act *a in s.acts)
        [controls addObject:@{ @"name" : a.name, @"kind" : a.kind, @"class" : a.cls, @"id" : a.ident ?: @"", @"label" : a.label ?: @"", @"spoken" : a.spoken ?: @"", @"ids" : a.ids ?: @[], @"classes" : a.classes ?: @[], @"destructive" : @(a.destructive), @"cut" : @(a.cut),
                               @"frame" : @[ @(finite_(a.frame.origin.x)), @(finite_(a.frame.origin.y)), @(finite_(a.frame.size.width)), @(finite_(a.frame.size.height)) ] }];
    wireSend(@{ @"problems" : gProblems, @"active" : @(active), @"controller" : s.controller ?: @"", @"visible" : s.visible ?: @[],
                @"alert" : s.alert ?: @"", @"isAlert" : s.alert ? @YES : @NO, @"alertCut" : @(s.alertCut), @"sheet" : @(s.sheet), @"remote" : @(s.remote),
                @"sig" : [NSString stringWithFormat:@"%llx", s.sig], @"result" : gResult, @"timeout" : @(timeout),
                @"settleMs" : @(finite_(nowMs() - gActed)), @"controls" : controls });
    gResult = @"ok";
}

static void look(void) {
    if (gDone || !gWaiting) return;
    double t = nowMs();
    if (UIApplication.sharedApplication.applicationState != UIApplicationStateActive) {
        if (!gInactiveSince) gInactiveSince = t;
        if (t - gInactiveSince > gPatience) report([Snap new], NO, NO);
        else lookAgain(10);
        return;
    }
    if (gInactiveSince) startWaiting(); // it came back: settle from here
    double early = gLooked + MIN(kLookGapMs, gLookTook * (gFast ? kFastLookShare : kLookShare)) - t;
    if (early > 0) {
        lookAgain(early);
        return;
    }
    // The look that may be the last one reads the controls as well.
    int looks = gFast ? 1 : 2;
    BOOL last = gLast && gStable + 1 >= looks && t - gChanged >= (gUnlaid ? kUnlaidMs : gFast ? kFastQuietMs : kQuietMs);
    Snap *s = last ? snapshotIfStill(gLast) : snapshot(NO);
    gLooked = nowMs(), gUnlaid = s.unlaid;
    if (!s.read) gLookTook = gLooked - t;
    if (s.moving || s.sig != gLast) gLast = s.moving ? 0 : s.sig, gChanged = t, gStable = 0;
    else gStable++;
    BOOL timeout = t - gActed > (gFirst ? kFirstMs : kGiveUpMs);
    if (!timeout && (gStable < looks || !s.read || (s.unlaid && t - gChanged < kUnlaidMs))) {
        lookAgain(1);
        return;
    }
    if (!s.read) s = snapshot(YES);
    Snap *after = snapshot(NO); // reading the controls can set off a layout or an animation
    if (!timeout && (after.moving || after.sig != gLast)) {
        gLast = 0, gStable = 0, gChanged = nowMs();
        lookAgain(1);
        return;
    }
    // Nothing to press means the next screen hasn't drawn yet. An alert UIKit
    // keeps hidden never gets anything, so that wait is short. It starts when
    // the tree goes quiet: an alert's own animation takes longer than this.
    BOOL hiddenAlert = [s.top isKindOfClass:UIAlertController.class] && t - gChanged > 200;
    if (!timeout && !s.acts.count && !s.remote && !hiddenAlert) {
        lookAgain(3);
        return;
    }
    if (gDrawn) framesSettled();
    report(s, YES, timeout);
}

// Nobody is deciding any more: press nothing, and hold nothing back.
static void finish(void) {
    gDone = YES;
    framesDone();
}

static void act(NSDictionary *m) {
    if (gDone) return;
    NSString *op = m[@"op"];
    if (gWaiting && ![op isEqualToString:@"stop"]) return; // out of turn
    if ([op isEqualToString:@"press"]) {
        NSUInteger i = [m[@"index"] unsignedIntegerValue];
        Act *a = i < gShown.acts.count ? gShown.acts[i] : nil;
        if (a && UIApplication.sharedApplication.applicationState == UIApplicationStateActive) a = stillThere(gShown, a, [m[@"numbers"] boolValue]);
        else a = nil;
        if (a) {
            press(a, ^{ startWaiting(); });
            return;
        }
        gResult = @"gone";
        startWaiting();
    } else if ([op isEqualToString:@"reset"]) {
        if (UIApplication.sharedApplication.applicationState == UIApplicationStateActive) goToRoot();
        startWaiting();
    } else if ([op isEqualToString:@"observe"]) {
        gPatience = MAX(kInactiveMs, [m[@"ms"] doubleValue]);
        if ([m[@"on"] length] && UIApplication.sharedApplication.applicationState == UIApplicationStateActive && uncover(m[@"on"], gShown.top)) gResult = @"uncovered";
        startWaiting();
    } else {
        finish();
    }
}

static void begin(NSString *server, NSString *token) {
    NSMutableArray *missing = [NSMutableArray array];
    touchReady(missing);
    hookAfterWarmup(gFast, missing);
    watchKeyboard();
    gProblems = missing;
    wireOpen(server, token, ^(NSDictionary *m) {
        if (m) act(m);
        else finish();
    });
    gTimer = CFRunLoopTimerCreateWithHandler(NULL, CFAbsoluteTimeGetCurrent() + 1e9, 1e9, 0, 0, ^(CFRunLoopTimerRef t) {});
    CFRunLoopAddTimer(CFRunLoopGetMain(), gTimer, kCFRunLoopCommonModes);
    CFRunLoopObserverRef o = CFRunLoopObserverCreateWithHandler(NULL, kCFRunLoopBeforeWaiting, true, NSIntegerMax,
        ^(CFRunLoopObserverRef ob, CFRunLoopActivity a) { @autoreleasepool { look(); } });
    CFRunLoopAddObserver(CFRunLoopGetMain(), o, kCFRunLoopCommonModes);
    if (missing.count) report([Snap new], NO, NO);
    else startWaiting();
    gFastReads = gFast;
    if (gFast) hooksStarted();
    if (gDrawn) framesReady(), smallerPictures(NSProcessInfo.processInfo.environment[@"EXPLORE_PICTURES"]);
}

__attribute__((constructor)) static void loaded(void) {
    NSDictionary *env = NSProcessInfo.processInfo.environment;
    NSString *server = env[@"EXPLORE_SERVER"], *token = env[@"EXPLORE_TOKEN"];
    if (!server.length || !token.length) return;
    gFast = [env[@"EXPLORE_FAST"] isEqualToString:@"1"];
    if ([env[@"EXPLORE_WIPE"] isEqualToString:NSBundle.mainBundle.bundleIdentifier]) wipeData(env[@"EXPLORE_WIPE_GROUPS"]);
    BOOL headless = [env[@"EXPLORE_HEADLESS"] isEqualToString:@"1"];
    gDrawn = gFast && !headless;
    if (gFast) idleQueues(env[@"EXPLORE_IDLE_QUEUES"]);
    hookBeforeLaunch(gFast, headless);
    // SwiftUI only builds the elements this library presses when something asks for them.
    void *ax = dlopen("/usr/lib/libAccessibility.dylib", RTLD_NOW);
    void (*automation)(int) = dlsym(ax ?: RTLD_DEFAULT, "_AXSSetAutomationEnabled");
    if (automation) automation(1);
    dispatch_after(dispatch_time(DISPATCH_TIME_NOW, [env[@"EXPLORE_WARMUP_MS"] longLongValue] * NSEC_PER_MSEC), dispatch_get_main_queue(),
                   ^{ begin(server, token); });
}
