// Fast mode's drawing: one frame for each screen the walk settles on. What an
// app commits on the way there is held back, so the simulator doesn't draw
// screens nobody could have seen, and the next one is let out only when the last
// is on the display. Without the private names below, the app draws as it likes.
#import "Explore.h"
#import <QuartzCore/QuartzCore.h>
#import <mach/mach.h>

@interface CAContext : NSObject
+ (NSArray<CAContext *> *)allContexts;
- (BOOL)valid;
- (CALayer *)layer;
- (mach_port_t)createFencePort;
- (void)setFencePort:(mach_port_t)port;
- (BOOL)waitForRenderingWithTimeout:(double)seconds;
@end

static const double kLongestFrame = 0.2; // seconds; then go on without it

static Class gContexts;                 // nil: leave the drawing alone
static mach_port_t gFences[64];
static int gHeld;
static dispatch_queue_t gWatch;
static dispatch_semaphore_t gDrawn;     // the last frame let out has been rendered

void framesReady(void) {
    Class c = NSClassFromString(@"CAContext");
    if (![c respondsToSelector:@selector(allContexts)]) return;
    for (NSString *s in @[ @"valid", @"layer", @"createFencePort", @"setFencePort:", @"waitForRenderingWithTimeout:" ])
        if (![c instancesRespondToSelector:NSSelectorFromString(s)]) return;
    gWatch = dispatch_queue_create("explore.frames", dispatch_queue_attr_make_with_qos_class(NULL, QOS_CLASS_USER_INTERACTIVE, 0));
    gContexts = c;
}

// hold keeps whatever is committed from now on from being drawn.
static void hold(NSArray<CAContext *> *contexts) {
    for (CAContext *c in contexts) {
        mach_port_t p = c.valid && gHeld < 64 ? [c createFencePort] : MACH_PORT_NULL;
        if (!p) continue;
        [c setFencePort:p];
        gFences[gHeld++] = p;
    }
}
static void release_(void) {
    [CATransaction flush]; // what was committed until now goes out as one frame
    while (gHeld) mach_port_deallocate(mach_task_self(), gFences[--gHeld]);
}

static CALayer *frontLayer(void) {
    UIWindow *front = nil;
    for (UIWindow *w in appWindows())
        if (!front || w.windowLevel >= front.windowLevel) front = w;
    CALayer *top = front.layer;
    while (top.superlayer) top = top.superlayer;
    return top;
}

void framesSettled(void) {
    if (!gContexts) return;
    if (gDrawn) dispatch_semaphore_wait(gDrawn, dispatch_time(DISPATCH_TIME_NOW, kLongestFrame * NSEC_PER_SEC));
    // A screen that looks like the last one still gets a frame, or there would be none to wait for.
    static unsigned step;
    CALayer *front = frontLayer();
    front.name = [NSString stringWithFormat:@"explore %u", ++step];
    release_();
    NSArray<CAContext *> *contexts = [gContexts allContexts];
    CAContext *screen = nil;
    for (CAContext *c in contexts)
        if (c.valid && c.layer == front) screen = c; // none: the next frame doesn't wait
    hold(contexts);
    dispatch_semaphore_t drawn = gDrawn = dispatch_semaphore_create(0);
    dispatch_async(gWatch, ^{
        [screen waitForRenderingWithTimeout:kLongestFrame];
        dispatch_semaphore_signal(drawn);
    });
}

void framesDone(void) {
    if (gContexts) release_();
    gContexts = nil;
}
