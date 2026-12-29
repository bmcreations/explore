// Changes to the app's process. The first group applies to every run and keeps
// it inside the app; the second is fast mode, which trades fidelity for speed.
#import "Explore.h"
#import <WebKit/WebKit.h>
#import <dlfcn.h>
#import <mach-o/getsect.h>
#import <mach/mach_time.h>
#import <objc/message.h>
#import <objc/runtime.h>

static BOOL hook(Class c, NSString *name, id block) {
    SEL s = NSSelectorFromString(name);
    Method m = c ? class_getInstanceMethod(c, s) : NULL;
    if (m) class_replaceMethod(c, s, imp_implementationWithBlock(block), method_getTypeEncoding(m));
    return m != NULL;
}

// ------------------------------------------------------------ staying in the app

// Links, passcode sheets and the two most common prompts are drawn by other
// processes. Each is answered "no" here, so none covers the app.
static void stayInside(void) {
    hook(UIApplication.class, @"openURL:options:completionHandler:", ^(id me, NSURL *u, id o, void (^done)(BOOL)) {
        if (done) dispatch_async(dispatch_get_main_queue(), ^{ done(NO); });
    });
    hook(UIScene.class, @"openURL:options:completionHandler:", ^(id me, NSURL *u, id o, void (^done)(BOOL)) {
        if (done) dispatch_async(dispatch_get_main_queue(), ^{ done(NO); });
    });
    hook(NSClassFromString(@"LAContext"), @"evaluatePolicy:localizedReason:reply:", ^(id me, NSInteger policy, NSString *why, void (^reply)(BOOL, NSError *)) {
        NSError *cancelled = [NSError errorWithDomain:@"com.apple.LocalAuthentication" code:-2 userInfo:nil];
        dispatch_async(dispatch_get_global_queue(0, 0), ^{ reply(NO, cancelled); });
    });
    hook(NSClassFromString(@"UNUserNotificationCenter"), @"requestAuthorizationWithOptions:completionHandler:", ^(id me, NSUInteger o, void (^done)(BOOL, NSError *)) {
        if (done) dispatch_async(dispatch_get_global_queue(0, 0), ^{ done(NO, nil); });
    });
    hook(UIApplication.class, @"setAlternateIconName:completionHandler:", ^(id me, NSString *n, void (^done)(NSError *)) {
        if (done) dispatch_async(dispatch_get_main_queue(), ^{ done(nil); });
    });
}

// ------------------------------------------------------------ knowing when it is still

static id gAnimator;                    // UIKit's own animator and its live list
static Ivar gAnimations;
static NSHashTable *gGraphLinks;        // SwiftUI's display links
static ptrdiff_t gNextUpdate;           // when each next wants to run; infinity when idle

BOOL animationsPending(void) {
    if (gAnimator && [object_getIvar(gAnimator, gAnimations) count]) return YES;
    for (id l in gGraphLinks)
        if (*(double *)((char *)(__bridge void *)l + gNextUpdate) < INFINITY) return YES;
    return NO;
}

static void watchAnimations(NSMutableArray *missing) {
    Class animator = NSClassFromString(@"UIAnimator");
    SEL shared = NSSelectorFromString(@"sharedAnimator");
    gAnimations = animator ? class_getInstanceVariable(animator, "_animations") : NULL;
    if (gAnimations && [animator respondsToSelector:shared]) gAnimator = ((id (*)(id, SEL))objc_msgSend)(animator, shared);
    if (!gAnimator) [missing addObject:@"UIAnimator._animations"];

    if (!dlopen("/System/Library/Frameworks/SwiftUI.framework/SwiftUI", RTLD_NOLOAD)) return; // this app has no SwiftUI
    Class link = NSClassFromString(@"SwiftUI.ViewGraphDisplayLink");
    SEL tick = NSSelectorFromString(@"displayLinkTimer:");
    Ivar next = link ? class_getInstanceVariable(link, "nextUpdate") : NULL;
    Method m = link ? class_getInstanceMethod(link, tick) : NULL;
    if (!next || !m) {
        [missing addObject:@"SwiftUI.ViewGraphDisplayLink.nextUpdate"];
        return;
    }
    gNextUpdate = ivar_getOffset(next);
    gGraphLinks = [NSHashTable weakObjectsHashTable];
    void (*old)(id, SEL, id) = (void *)method_getImplementation(m);
    method_setImplementation(m, imp_implementationWithBlock(^(id me, id arg) {
        if (![gGraphLinks containsObject:me]) [gGraphLinks addObject:me];
        old(me, tick, arg);
    }));
}

// ------------------------------------------------------------ fast mode

static BOOL gAhead;                     // the clock runs ahead
static double gLead;                    // by this much so far
static const double kLeap = 0.2;        // added on every frame, longer than most transitions

// lead is how far ahead the clock is in the frame that began at began.
static double lead(double began, double *last) {
    if (gAhead && began != *last) *last = began, gLead += kLeap; // once a frame
    return gLead;
}

// Animations that step on each frame read the time from the frame. Give them
// one well past their end.
static void hurryFrames(NSMutableArray *missing) {
    static double lastTick, lastUpdate;
    SEL stamp = @selector(timestamp), target = @selector(targetTimestamp);
    Method a = class_getInstanceMethod(CADisplayLink.class, stamp), b = class_getInstanceMethod(CADisplayLink.class, target);
    double (*began)(id, SEL) = (void *)method_getImplementation(a), (*ends)(id, SEL) = (void *)method_getImplementation(b);
    method_setImplementation(a, imp_implementationWithBlock(^double(id l) {
        double t = began(l, stamp);
        return t + lead(t, &lastTick);
    }));
    method_setImplementation(b, imp_implementationWithBlock(^double(id l) { return ends(l, target) + lead(began(l, stamp), &lastTick); }));
    Class info = NSClassFromString(@"UIUpdateInfo");
    SEL s = NSSelectorFromString(@"modelTime");
    Method m = info ? class_getInstanceMethod(info, s) : NULL;
    if (m) {
        double (*old)(id, SEL) = (void *)method_getImplementation(m);
        method_setImplementation(m, imp_implementationWithBlock(^double(id i) {
            double t = old(i, s);
            return t + lead(t, &lastUpdate);
        }));
    }
    if (!hook(NSClassFromString(@"UIAnimation"), @"fractionForTime:", ^float(id me, double t) { return 1; }))
        [missing addObject:@"UIAnimation fractionForTime:"];
}

// UIKit and QuartzCore wait for the next 60 Hz frame on a mach timer. In a
// simulator nothing is shown at that moment, so the frame can start at once:
// their timers are set for a millisecond from now. Timers set by anything else
// keep their time. Where these private names are missing, frames run at 60 Hz.
kern_return_t mk_timer_arm(mach_port_t, uint64_t);
kern_return_t mk_timer_arm_leeway(mach_port_t, uint64_t, uint64_t, uint64_t);

typedef struct { const char *start; unsigned long size; } Code;
static Code gQuartzCore, gUpdateCycle;
static uint64_t gMillisecond;           // in mach time

static Code codeAround(const void *symbol) {
    Dl_info i;
    Code c = {0};
    if (symbol && dladdr(symbol, &i)) c.start = (const char *)getsegmentdata(i.dli_fbase, "__TEXT", &c.size);
    return c;
}
static uint64_t frameTime(uint64_t at, Code c, const void *caller) {
    if (!gAhead || (uintptr_t)caller - (uintptr_t)c.start >= c.size) return at;
    return MIN(at, mach_absolute_time() + gMillisecond);
}
static kern_return_t arm(mach_port_t port, uint64_t at) {
    return mk_timer_arm(port, frameTime(at, gQuartzCore, __builtin_return_address(0)));
}
static kern_return_t armLeeway(mach_port_t port, uint64_t flags, uint64_t at, uint64_t leeway) {
    return mk_timer_arm_leeway(port, flags, frameTime(at, gUpdateCycle, __builtin_return_address(0)), leeway);
}
__attribute__((used, section("__DATA,__interpose"))) static const struct { const void *ours, *theirs; } kSwaps[] = {
    { arm, mk_timer_arm }, { armLeeway, mk_timer_arm_leeway },
};

static void findFrameTimers(void) {
    mach_timebase_info_data_t tb;
    mach_timebase_info(&tb);
    gMillisecond = NSEC_PER_MSEC * tb.denom / tb.numer;
    gQuartzCore = codeAround(dlsym(RTLD_DEFAULT, "CACurrentMediaTime"));
    void *uc = dlopen("/System/Library/PrivateFrameworks/UpdateCycle.framework/UpdateCycle", RTLD_NOW);
    if (uc) gUpdateCycle = codeAround(dlsym(uc, "UCTimeNow"));
}

static void hurryLayers(void) {
    for (UIScene *sc in UIApplication.sharedApplication.connectedScenes)
        if ([sc isKindOfClass:UIWindowScene.class])
            for (UIWindow *w in ((UIWindowScene *)sc).windows)
                if (w.layer.speed != 100) w.layer.speed = 100;
}

static void noKeyboard(void) {
    for (NSString *c in @[ @"UIKeyboardSceneDelegate", @"UIPeripheralHost" ])
        for (NSString *s in @[ @"automaticAppearanceEnabled", @"automaticAppearanceReallyEnabled", @"automaticAppearanceEnabledInternal" ])
            hook(NSClassFromString(c), s, ^BOOL(id me) { return NO; });
}

// Web views stay blank and never start a content process. WebKit is left
// believing the process is still starting.
static void noWeb(void) {
    for (NSString *cn in @[ @"BEWebContentProcess", @"BERenderingProcess" ]) {
        Class c = NSClassFromString(cn);
        unsigned n = 0;
        Method *ms = c ? class_copyMethodList(object_getClass(c), &n) : NULL;
        for (unsigned i = 0; i < n; i++) {
            const char *name = sel_getName(method_getName(ms[i]));
            if (!strstr(name, "ompletion:")) continue;
            if (strstr(name, "undleID:"))
                method_setImplementation(ms[i], imp_implementationWithBlock(^(id me, id bundle, id interrupted, id done) {}));
            else
                method_setImplementation(ms[i], imp_implementationWithBlock(^(id me, id interrupted, id done) {}));
        }
        free(ms);
    }
    Class c = WKWebView.class;
    for (NSString *s in @[ @"loadRequest:", @"loadHTMLString:baseURL:", @"loadFileURL:allowingReadAccessToURL:", @"loadFileRequest:allowingReadAccessToURL:",
                           @"loadData:MIMEType:characterEncodingName:baseURL:", @"loadSimulatedRequest:response:responseData:",
                           @"loadSimulatedRequest:responseHTMLString:", @"reload", @"reloadFromOrigin" ])
        hook(c, s, ^id(id me) { return nil; });
    hook(c, @"setInteractionState:", ^(id me, id state) {});
    typedef void (^Done)(id, NSError *);
    void (^refuse)(Done) = ^(Done d) {
        if (d) dispatch_async(dispatch_get_main_queue(), ^{ d(nil, [NSError errorWithDomain:WKErrorDomain code:WKErrorWebViewInvalidated userInfo:nil]); });
    };
    hook(c, @"evaluateJavaScript:completionHandler:", ^(id me, id js, Done d) { refuse(d); });
    hook(c, @"evaluateJavaScript:inFrame:inContentWorld:completionHandler:", ^(id me, id js, id f, id w, Done d) { refuse(d); });
    hook(c, @"callAsyncJavaScript:arguments:inFrame:inContentWorld:completionHandler:", ^(id me, id js, id a, id f, id w, Done d) { refuse(d); });
}

// ------------------------------------------------------------ entry points

void hookBeforeLaunch(BOOL fast) {
    stayInside();
    if (fast) noWeb(); // the app may load its first page before anything else runs
}

void hookAfterWarmup(BOOL fast, NSMutableArray<NSString *> *missing) {
    watchAnimations(missing);
    if (!fast) return;
    hurryFrames(missing);
    noKeyboard();
    [UIView setAnimationsEnabled:NO];
    hurryLayers();
    [NSNotificationCenter.defaultCenter addObserverForName:UIWindowDidBecomeVisibleNotification object:nil queue:nil
                                                usingBlock:^(NSNotification *n) { hurryLayers(); }];
}

void hooksStarted(void) {
    findFrameTimers();
    gAhead = YES;
}

// wipeData empties the app's containers before its code runs, so the launch is a
// first launch. The keychain is not touched.
void wipeData(NSString *groups) {
    NSFileManager *fm = NSFileManager.defaultManager;
    NSString *bid = NSBundle.mainBundle.bundleIdentifier;
    [NSUserDefaults.standardUserDefaults removePersistentDomainForName:bid];
    NSMutableArray *dirs = [NSMutableArray array];
    for (NSString *d in @[ @"Documents", @"Library", @"tmp" ]) [dirs addObject:[NSHomeDirectory() stringByAppendingPathComponent:d]];
    for (NSString *g in [groups componentsSeparatedByString:@","]) {
        NSString *path = g.length ? [fm containerURLForSecurityApplicationGroupIdentifier:g].path : nil;
        if (!path) continue;
        [[[NSUserDefaults alloc] initWithSuiteName:g] removePersistentDomainForName:g];
        [dirs addObject:path];
    }
    NSSet *keepFolder = [NSSet setWithObjects:@"Library", @"Caches", @"Application Support", nil];
    for (NSString *dir in dirs)
        for (NSString *f in [fm contentsOfDirectoryAtPath:dir error:nil]) {
            if ([f hasPrefix:@".com.apple"] || [f isEqualToString:@"Preferences"]) continue; // preferences went through cfprefsd above
            NSString *path = [dir stringByAppendingPathComponent:f];
            if (![keepFolder containsObject:f]) {
                [fm removeItemAtPath:path error:nil];
                continue;
            }
            for (NSString *k in [fm contentsOfDirectoryAtPath:path error:nil])
                if (![k isEqualToString:@"Preferences"]) [fm removeItemAtPath:[path stringByAppendingPathComponent:k] error:nil];
        }
}
