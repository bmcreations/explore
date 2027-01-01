// Changes to the app's process. The first group applies to every run and keeps
// it inside the app; the second is fast mode, which trades fidelity for speed.
#import "Explore.h"
#import <WebKit/WebKit.h>
#import <dlfcn.h>
#import <mach-o/getsect.h>
#import <mach/mach_time.h>
#import <objc/message.h>
#import <objc/runtime.h>
#import <os/lock.h>
#import <os/log.h>
#import <os/signpost.h>
#import <pwd.h>

static BOOL hook(Class c, NSString *name, id block) {
    SEL s = NSSelectorFromString(name);
    Method m = c ? class_getInstanceMethod(c, s) : NULL;
    if (m) class_replaceMethod(c, s, imp_implementationWithBlock(block), method_getTypeEncoding(m));
    return m != NULL;
}

// ------------------------------------------------------------ staying in the app

static _Atomic int gAnswers;            // given, but not yet heard by the app

BOOL answersPending(void) { return gAnswers > 0; }

// answer calls back on a background queue, as iOS does. The main run loop knows
// nothing of that, so the next look waits until the app has heard it.
static void answer(void (^reply)(void)) {
    gAnswers++;
    dispatch_async(dispatch_get_global_queue(0, 0), ^{
        reply();
        gAnswers--;
    });
}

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
        answer(^{ reply(NO, cancelled); });
    });
    hook(NSClassFromString(@"UNUserNotificationCenter"), @"requestAuthorizationWithOptions:completionHandler:", ^(id me, NSUInteger o, void (^done)(BOOL, NSError *)) {
        if (done) answer(^{ done(NO, nil); });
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

// SwiftUI's graph works out how to compare each type of view value field by
// field, on a background queue that kept one core busy for a whole run. Until
// that is done it compares the bytes, which only redraws more than it must. In
// fast mode the queue never runs.
static _Atomic(const Code *) gGraph;     // set once, read on any thread

static void findLayouts(void) {
    void *ag = dlopen("/System/Library/PrivateFrameworks/AttributeGraph.framework/AttributeGraph", RTLD_NOLOAD);
    static Code c;
    if (ag) c = codeAround(dlsym(ag, "AGGraphCreate")), gGraph = &c;
}
static void asyncF(dispatch_queue_t q, void *context, dispatch_function_t f) {
    const Code *c = gGraph;
    if (c && (uintptr_t)f - (uintptr_t)c->start < c->size && q == dispatch_get_global_queue(QOS_CLASS_UTILITY, 0)) return;
    dispatch_async_f(q, context, f);
}

static BOOL gQuiet; // fast mode, for the functions replaced in every run

// Asking for a file's attributes looks up its owner's name, which reads the
// Mac's user list from disk each time. The last answer is kept.
static int userByID(uid_t uid, struct passwd *out, char *buf, size_t size, struct passwd **found) {
    static os_unfair_lock lock = OS_UNFAIR_LOCK_INIT;
    static struct passwd kept;
    static char text[4096];
    static size_t used; // of text; 0 before the first answer
    static BOOL known;  // whether that user exists
    static uid_t asked;
    os_unfair_lock_lock(&lock);
    if (!used || asked != uid) {
        struct passwd *p = NULL;
        used = 0, asked = uid;
        if (!getpwuid_r(uid, &kept, text, sizeof text, &p)) {
            known = p != NULL, used = known || gQuiet;
            const char *fields[] = { kept.pw_name, kept.pw_passwd, kept.pw_class, kept.pw_gecos, kept.pw_dir, kept.pw_shell };
            for (int i = 0; known && i < 6; i++)
                if (fields[i] >= text && fields[i] < text + sizeof text) used = MAX(used, (size_t)(fields[i] - text) + strlen(fields[i]) + 1);
        }
    }
    BOOL ok = used && size >= used;
    if (ok && known) {
        memcpy(buf, text, used);
        *out = kept;
        char **fields[] = { &out->pw_name, &out->pw_passwd, &out->pw_class, &out->pw_gecos, &out->pw_dir, &out->pw_shell };
        for (int i = 0; i < 6; i++)
            if (*fields[i] >= text && *fields[i] < text + sizeof text) *fields[i] = buf + (*fields[i] - text);
    }
    if (ok) *found = known ? out : NULL;
    os_unfair_lock_unlock(&lock);
    return ok ? 0 : getpwuid_r(uid, out, buf, size, found);
}

// Messages for the system log are written out, sent to the log and read by
// whoever follows it. In fast mode nothing is logged.

static bool logs(os_log_t log, os_log_type_t type) { return !gQuiet && os_log_type_enabled(log, type); }
static bool signs(os_log_t log) { return !gQuiet && os_signpost_enabled(log); }
#define QUIET(name) \
    static void name##_quiet(void *image, os_log_t log, os_log_type_t type, const char *format, uint8_t *buf, uint32_t size) { \
        if (!gQuiet) name(image, log, type, format, buf, size); \
    }
QUIET(_os_log_impl)
QUIET(_os_log_debug_impl)
QUIET(_os_log_error_impl)
QUIET(_os_log_fault_impl)
int kdebug_trace(uint32_t, uint64_t, uint64_t, uint64_t, uint64_t);
static int trace(uint32_t code, uint64_t a, uint64_t b, uint64_t c, uint64_t d) { return gQuiet ? 0 : kdebug_trace(code, a, b, c, d); }

// An app can log to a file of its own as well, on a queue that keeps a core busy.
// Queues the app file names are made as usual and never run. The first label is
// stored before the app's code starts, and none changes after that.
static NSArray<NSData *> *gIdle;

void idleQueues(NSString *labels) {
    NSMutableArray *all = [NSMutableArray array];
    for (NSString *l in [labels componentsSeparatedByString:@","])
        if (l.length) [all addObject:[l dataUsingEncoding:NSUTF8StringEncoding]];
    gIdle = all.count ? all : nil;
}
NS_RETURNS_RETAINED static dispatch_queue_t idle(dispatch_queue_t q, const char *label) {
    for (NSData *l in label ? gIdle : nil)
        if (!strncmp(label, l.bytes, l.length)) {
            dispatch_suspend(q);
            (void)CFBridgingRetain(q); // a suspended queue must not be freed
            break;
        }
    return q;
}
NS_RETURNS_RETAINED static dispatch_queue_t makeQueue(const char *label, dispatch_queue_attr_t a) {
    return idle(dispatch_queue_create(label, a), label);
}
NS_RETURNS_RETAINED static dispatch_queue_t makeQueueOn(const char *label, dispatch_queue_attr_t a, dispatch_queue_t target) {
    return idle(dispatch_queue_create_with_target(label, a, target), label);
}

__attribute__((used, section("__DATA,__interpose"))) static const struct { const void *ours, *theirs; } kSwaps[] = {
    { arm, mk_timer_arm }, { armLeeway, mk_timer_arm_leeway }, { asyncF, dispatch_async_f }, { userByID, getpwuid_r },
    { logs, os_log_type_enabled }, { signs, os_signpost_enabled }, { trace, kdebug_trace }, { _os_log_impl_quiet, _os_log_impl },
    { _os_log_debug_impl_quiet, _os_log_debug_impl }, { _os_log_error_impl_quiet, _os_log_error_impl },
    { _os_log_fault_impl_quiet, _os_log_fault_impl }, { makeQueue, dispatch_queue_create }, { makeQueueOn, dispatch_queue_create_with_target },
};

static void findFrameTimers(void) {
    mach_timebase_info_data_t tb;
    mach_timebase_info(&tb);
    gMillisecond = NSEC_PER_MSEC * tb.denom / tb.numer;
    gQuartzCore = codeAround(dlsym(RTLD_DEFAULT, "CACurrentMediaTime"));
    void *uc = dlopen("/System/Library/PrivateFrameworks/UpdateCycle.framework/UpdateCycle", RTLD_NOW);
    if (uc) gUpdateCycle = codeAround(dlsym(uc, "UCTimeNow"));
}

static BOOL gHeadless;

static void hurryLayers(void) {
    for (UIScene *sc in UIApplication.sharedApplication.connectedScenes)
        if ([sc isKindOfClass:UIWindowScene.class])
            for (UIWindow *w in ((UIWindowScene *)sc).windows) {
                if (w.layer.speed != 100) w.layer.speed = 100;
                // Above a window are layers no view owns. With the top one hidden
                // nothing is drawn, and every view still says it is visible.
                CALayer *top = w.layer;
                while (top.superlayer) top = top.superlayer;
                if (gHeadless && top != w.layer) top.hidden = YES;
            }
}

// A push, a pop or a presentation takes many frames to get through even with its
// animation sped up, and draws each of them. Without the animation the new screen
// is drawn once. This includes an app's own transitions, unless a subclass runs
// them without calling UIKit's method.
static void noTransitions(void) {
    Class nav = UINavigationController.class, any = UIViewController.class;
    SEL push = @selector(pushViewController:animated:), pop = @selector(popViewControllerAnimated:);
    SEL popRoot = @selector(popToRootViewControllerAnimated:), popTo = @selector(popToViewController:animated:);
    SEL set = @selector(setViewControllers:animated:);
    SEL present = @selector(presentViewController:animated:completion:), dismiss = @selector(dismissViewControllerAnimated:completion:);
    void (*oldPush)(id, SEL, id, BOOL) = (void *)class_getMethodImplementation(nav, push);
    id (*oldPop)(id, SEL, BOOL) = (void *)class_getMethodImplementation(nav, pop);
    id (*oldPopRoot)(id, SEL, BOOL) = (void *)class_getMethodImplementation(nav, popRoot);
    id (*oldPopTo)(id, SEL, id, BOOL) = (void *)class_getMethodImplementation(nav, popTo);
    void (*oldSet)(id, SEL, id, BOOL) = (void *)class_getMethodImplementation(nav, set);
    void (*oldPresent)(id, SEL, id, BOOL, id) = (void *)class_getMethodImplementation(any, present);
    void (*oldDismiss)(id, SEL, BOOL, id) = (void *)class_getMethodImplementation(any, dismiss);
    hook(nav, NSStringFromSelector(push), ^(id me, id c, BOOL animated) { oldPush(me, push, c, NO); });
    hook(nav, NSStringFromSelector(pop), ^id(id me, BOOL animated) { return oldPop(me, pop, NO); });
    hook(nav, NSStringFromSelector(popRoot), ^id(id me, BOOL animated) { return oldPopRoot(me, popRoot, NO); });
    hook(nav, NSStringFromSelector(popTo), ^id(id me, id c, BOOL animated) { return oldPopTo(me, popTo, c, NO); });
    hook(nav, NSStringFromSelector(set), ^(id me, id all, BOOL animated) { oldSet(me, set, all, NO); });
    hook(any, NSStringFromSelector(present), ^(id me, id c, BOOL animated, id done) { oldPresent(me, present, c, NO, done); });
    hook(any, NSStringFromSelector(dismiss), ^(id me, BOOL animated, id done) { oldDismiss(me, dismiss, NO, done); });
}

// A spinner is drawn again for every frame for as long as it is on screen, and
// never settles anything. Each animation without an end stays on its first frame.
static const float kEndless = 1e6; // UIKit and SwiftUI write "forever" as different very large numbers
static void noEndlessAnimations(void) {
    SEL add = @selector(addAnimation:forKey:);
    void (*old)(id, SEL, CAAnimation *, NSString *) = (void *)class_getMethodImplementation(CALayer.class, add);
    hook(CALayer.class, NSStringFromSelector(add), ^(id me, CAAnimation *a, NSString *key) {
        if (a.repeatCount > kEndless || a.repeatDuration > kEndless) {
            a = [a copy];
            a.speed = 0, a.repeatCount = 1, a.repeatDuration = 0;
        }
        old(me, add, a, key);
    });
}

static void noKeyboard(void) {
    for (NSString *c in @[ @"UIKeyboardSceneDelegate", @"UIPeripheralHost" ])
        for (NSString *s in @[ @"automaticAppearanceEnabled", @"automaticAppearanceReallyEnabled", @"automaticAppearanceEnabledInternal" ])
            hook(NSClassFromString(c), s, ^BOOL(id me) { return NO; });
    // It never shows, but its keys were still laid out for every text field.
    hook(NSClassFromString(@"UIKeyboardImpl"), @"updateLayout", ^(id me) {});
    // Nor does what goes with it have to follow the text field being edited.
    hook(NSClassFromString(@"UIKeyboardSceneDelegate"), @"_reloadInputViewsForResponder:force:fromBecomeFirstResponder:",
         ^(id me, id responder, BOOL force, BOOL first) {});
}

// With nothing drawn, pictures are only work: each one a layer is given is
// copied for the render server, and each one the app draws is painted.
static size_t blankBytes(void *info, void *to, size_t n) {
    memset(to, 0, n);
    return n;
}
static void rewindBlank(void *info) {}
static off_t skipBlank(void *info, off_t n) { return n; }
static UIImage *blankImage(CGSize size, CGFloat scale) {
    size_t w = ceil(size.width * scale), h = ceil(size.height * scale);
    if (!w || !h) return nil;
    CGDataProviderSequentialCallbacks cb = { 0, blankBytes, skipBlank, rewindBlank, NULL };
    CGDataProviderRef d = CGDataProviderCreateSequential(NULL, &cb);
    CGColorSpaceRef rgb = CGColorSpaceCreateDeviceRGB();
    CGImageRef i = CGImageCreate(w, h, 8, 32, w * 4, rgb, (CGBitmapInfo)kCGImageAlphaPremultipliedLast, d, NULL, false, kCGRenderingIntentDefault);
    UIImage *image = i ? [UIImage imageWithCGImage:i scale:scale orientation:UIImageOrientationUp] : nil;
    CGImageRelease(i), CGColorSpaceRelease(rgb), CGDataProviderRelease(d);
    return image;
}
static void noPictures(void) {
    hook(UIView.class, @"drawViewHierarchyInRect:afterScreenUpdates:", ^BOOL(id me, CGRect r, BOOL after) { return NO; });
    SEL set = @selector(setContents:);
    void (*old)(id, SEL, id) = (void *)class_getMethodImplementation(CALayer.class, set);
    hook(CALayer.class, NSStringFromSelector(set), ^(id me, id contents) { old(me, set, nil); });
    SEL now = @selector(currentImage);
    UIImage *(*drawn)(id, SEL) = (void *)class_getMethodImplementation(UIGraphicsImageRendererContext.class, now);
    hook(UIGraphicsImageRendererContext.class, NSStringFromSelector(now), ^UIImage *(UIGraphicsImageRendererContext *me) {
        return blankImage(me.format.bounds.size, ((UIGraphicsImageRendererFormat *)me.format).scale) ?: drawn(me, now);
    });
}

// The share sheet and the photo picker are drawn by other processes, which the
// explorer can't see into. They aren't started, so both stay empty.
static void noOtherProcesses(void) {
    hook(UIActivityViewController.class, @"_createMainPresenterIfNeeded", ^(id me) {});
    Class c = NSClassFromString(@"NSExtension");
    SEL start = NSSelectorFromString(@"_instantiateViewControllerWithInputItems:asAccessory:traitCollection:listenerEndpoint:connectionHandler:");
    void (*old)(id, SEL, id, BOOL, id, id, id) = [c instancesRespondToSelector:start] ? (void *)class_getMethodImplementation(c, start) : NULL;
    if (old) hook(c, NSStringFromSelector(start), ^(id me, id items, BOOL accessory, id traits, id endpoint, id done) {
        BOOL picker = [me respondsToSelector:@selector(identifier)] && [[me identifier] isEqual:@"com.apple.mobileslideshow.photospicker"];
        if (!picker) old(me, start, items, accessory, traits, endpoint, done); // a picker is left believing it is still starting
    });
}

// Web views stay blank and never start a content or a networking process.
// WebKit is left believing each is still starting.
static void noWeb(void) {
    for (NSString *cn in @[ @"BEWebContentProcess", @"BERenderingProcess", @"BENetworkingProcess" ]) {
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
    // Rules for blocking what pages load take most of a second to compile.
    void (^noRules)(void (^)(WKContentRuleList *, NSError *)) = ^(void (^d)(WKContentRuleList *, NSError *)) {
        if (d) dispatch_async(dispatch_get_main_queue(), ^{ d(nil, [NSError errorWithDomain:WKErrorDomain code:WKErrorContentRuleListStoreCompileFailed userInfo:nil]); });
    };
    hook(WKContentRuleListStore.class, @"compileContentRuleListForIdentifier:encodedContentRuleList:completionHandler:",
         ^(id me, id name, id rules, void (^d)(WKContentRuleList *, NSError *)) { noRules(d); });
    hook(c, @"setInteractionState:", ^(id me, id state) {});
    typedef void (^Done)(id, NSError *);
    void (^refuse)(Done) = ^(Done d) {
        if (d) dispatch_async(dispatch_get_main_queue(), ^{ d(nil, [NSError errorWithDomain:WKErrorDomain code:WKErrorWebViewInvalidated userInfo:nil]); });
    };
    // Cookies and site data are kept by the networking process: there are none.
    void (^none)(void (^)(id)) = ^(void (^d)(id)) { if (d) dispatch_async(dispatch_get_main_queue(), ^{ d(@[]); }); };
    void (^finish)(dispatch_block_t) = ^(dispatch_block_t d) { if (d) dispatch_async(dispatch_get_main_queue(), d); };
    hook(WKHTTPCookieStore.class, @"getAllCookies:", ^(id me, void (^d)(id)) { none(d); });
    hook(WKHTTPCookieStore.class, @"setCookie:completionHandler:", ^(id me, id cookie, dispatch_block_t d) { finish(d); });
    hook(WKHTTPCookieStore.class, @"setCookies:completionHandler:", ^(id me, id cookies, dispatch_block_t d) { finish(d); });
    hook(WKHTTPCookieStore.class, @"deleteCookie:completionHandler:", ^(id me, id cookie, dispatch_block_t d) { finish(d); });
    hook(WKWebsiteDataStore.class, @"fetchDataRecordsOfTypes:completionHandler:", ^(id me, id types, void (^d)(id)) { none(d); });
    hook(WKWebsiteDataStore.class, @"removeDataOfTypes:forDataRecords:completionHandler:", ^(id me, id types, id records, dispatch_block_t d) { finish(d); });
    hook(WKWebsiteDataStore.class, @"removeDataOfTypes:modifiedSince:completionHandler:", ^(id me, id types, id since, dispatch_block_t d) { finish(d); });
    hook(c, @"evaluateJavaScript:completionHandler:", ^(id me, id js, Done d) { refuse(d); });
    hook(c, @"evaluateJavaScript:inFrame:inContentWorld:completionHandler:", ^(id me, id js, id f, id w, Done d) { refuse(d); });
    hook(c, @"callAsyncJavaScript:arguments:inFrame:inContentWorld:completionHandler:", ^(id me, id js, id a, id f, id w, Done d) { refuse(d); });
}

// Each coordinated read or write asks two system processes for permission, and
// an app that logs to a file can do that on every line. Nothing else is using
// the app's files here, so it is granted at once. When the app watches its own
// files, coordination stays as it was, because the watchers have to be told.
static void noFileClaims(void) {
    typedef void (^Access)(NSURL *);
    SEL read = @selector(coordinateReadingItemAtURL:options:error:byAccessor:);
    SEL write = @selector(coordinateWritingItemAtURL:options:error:byAccessor:);
    void (*oldRead)(id, SEL, NSURL *, NSUInteger, NSError **, Access) = (void *)class_getMethodImplementation(NSFileCoordinator.class, read);
    void (*oldWrite)(id, SEL, NSURL *, NSUInteger, NSError **, Access) = (void *)class_getMethodImplementation(NSFileCoordinator.class, write);
    hook(NSFileCoordinator.class, NSStringFromSelector(read), ^(id me, NSURL *u, NSUInteger o, NSError **e, Access go) {
        if ((o & NSFileCoordinatorReadingForUploading) || NSFileCoordinator.filePresenters.count) oldRead(me, read, u, o, e, go);
        else go(u);
    });
    hook(NSFileCoordinator.class, NSStringFromSelector(write), ^(id me, NSURL *u, NSUInteger o, NSError **e, Access go) {
        if (NSFileCoordinator.filePresenters.count) oldWrite(me, write, u, o, e, go);
        else go(u);
    });
}

// ------------------------------------------------------------ entry points

void hookBeforeLaunch(BOOL fast, BOOL headless) {
    gHeadless = headless;
    stayInside();
    if (!fast) return;
    gQuiet = YES;
    indexConformances();
    findLayouts();
    noFileClaims();
    noWeb(); // the app may load its first page before anything else runs
}

void hookAfterWarmup(BOOL fast, NSMutableArray<NSString *> *missing) {
    watchAnimations(missing);
    if (!fast) return;
    hurryFrames(missing);
    noKeyboard();
    noOtherProcesses();
    [UIView setAnimationsEnabled:NO];
    noTransitions();
    noEndlessAnimations();
    if (gHeadless) noPictures();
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
    NSString *shaders = [NSHomeDirectory() stringByAppendingPathComponent:[@"Library/Caches/" stringByAppendingString:bid]];
    NSSet *keepFolder = [NSSet setWithObjects:@"Library", @"Caches", @"Application Support", nil];
    for (NSString *dir in dirs)
        for (NSString *f in [fm contentsOfDirectoryAtPath:dir error:nil]) {
            if ([f hasPrefix:@".com.apple"] || [f isEqualToString:@"Preferences"]) continue; // preferences went through cfprefsd above
            NSString *path = [dir stringByAppendingPathComponent:f];
            if (![keepFolder containsObject:f]) {
                [fm removeItemAtPath:path error:nil];
                continue;
            }
            for (NSString *k in [fm contentsOfDirectoryAtPath:path error:nil]) {
                if ([k isEqualToString:@"Preferences"]) continue;
                NSString *inside = [path stringByAppendingPathComponent:k];
                BOOL folder = NO;
                if (![inside isEqualToString:shaders] || ![fm fileExistsAtPath:inside isDirectory:&folder] || !folder) {
                    [fm removeItemAtPath:inside error:nil];
                    continue;
                }
                // Among the app's own caches is the system's, of compiled
                // shaders. It says nothing about the app and is slow to rebuild.
                for (NSString *c in [fm contentsOfDirectoryAtPath:inside error:nil])
                    if (![c hasPrefix:@"com.apple.metal"]) [fm removeItemAtPath:[inside stringByAppendingPathComponent:c] error:nil];
            }
        }
}
