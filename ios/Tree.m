// Reading the live view tree: what is visible, whether it is still moving, and
// which controls a finger could reach.
#import "Explore.h"
#import <WebKit/WebKit.h>

@implementation Act @end
@implementation Snap @end

static const uint64_t kSeed = 14695981039346656037ULL, kPrime = 1099511628211ULL;
static uint64_t mix(uint64_t h, NSString *s) {
    for (const char *c = s.UTF8String; c && *c; c++) h = (h ^ (uint8_t)*c) * kPrime;
    return (h ^ 0xff) * kPrime;
}
static uint64_t mixInt(uint64_t h, uint64_t n) { return (h ^ n) * kPrime; }

static CGRect gKeyboard; // on screen, or empty
void watchKeyboard(void) {
    [NSNotificationCenter.defaultCenter addObserverForName:UIKeyboardWillChangeFrameNotification object:nil queue:nil
        usingBlock:^(NSNotification *n) { gKeyboard = [n.userInfo[UIKeyboardFrameEndUserInfoKey] CGRectValue]; }];
    [NSNotificationCenter.defaultCenter addObserverForName:UIKeyboardDidHideNotification object:nil queue:nil
        usingBlock:^(NSNotification *n) { gKeyboard = CGRectZero; }];
}

// The app's own windows, back to front as UIKit lists them.
NSArray<UIWindow *> *appWindows(void) {
    NSMutableArray *a = [NSMutableArray array];
    for (UIScene *sc in UIApplication.sharedApplication.connectedScenes) {
        if (![sc isKindOfClass:UIWindowScene.class]) continue;
        for (UIWindow *w in ((UIWindowScene *)sc).windows) {
            NSString *c = NSStringFromClass(w.class);
            if (!w.hidden && ![c containsString:@"Keyboard"] && ![c containsString:@"TextEffects"] && ![c containsString:@"StatusBar"])
                [a addObject:w];
        }
    }
    return a;
}

// The same windows, front to back: what a touch is offered to in turn.
static NSArray<UIWindow *> *frontToBack(void) {
    return [appWindows().reverseObjectEnumerator.allObjects
        sortedArrayWithOptions:NSSortStable usingComparator:^NSComparisonResult(UIWindow *a, UIWindow *b) {
            return a.windowLevel > b.windowLevel ? NSOrderedAscending : a.windowLevel < b.windowLevel ? NSOrderedDescending : NSOrderedSame;
        }];
}
static NSArray<UIWindow *> *gFront; // set while a snapshot looks for controls

// What a finger at p, in w's coordinates, would land on; nil when that is not
// in w: another window is in front, or the keyboard is.
static UIView *fingerHit(CGPoint p, UIWindow *w) {
    if (CGRectContainsPoint(gKeyboard, [w convertPoint:p toCoordinateSpace:w.screen.coordinateSpace])) return nil;
    for (UIWindow *o in gFront) {
        UIView *h = [o hitTest:[o convertPoint:p fromWindow:w] withEvent:nil];
        if (h && h != o) return o == w ? h : nil;
    }
    return nil;
}

// A scroll view counts when a finger somewhere in its visible part would drag it.
static BOOL scrollReachable(UIView *v, UIWindow *w) {
    CGRect r = CGRectIntersection([v convertRect:v.bounds toView:nil], w.bounds);
    if (CGRectIsNull(r)) return NO;
    for (int i = 1; i <= 3; i++) {
        UIView *h = fingerHit(CGPointMake(CGRectGetMidX(r), r.origin.y + r.size.height * i / 4), w);
        if (h && [h isDescendantOfView:v]) return YES;
    }
    return NO;
}

static NSString *ownText(UIView *v) {
    if ([v isKindOfClass:UILabel.class]) return ((UILabel *)v).text;
    if ([v isKindOfClass:UIButton.class]) return ((UIButton *)v).currentTitle ?: v.accessibilityIdentifier;
    if ([v isKindOfClass:UITextField.class]) return ((UITextField *)v).placeholder;
    return v.accessibilityIdentifier;
}
static NSString *firstText(UIView *v, int depth) {
    if ([v isKindOfClass:UILabel.class] && ((UILabel *)v).text.length) return ((UILabel *)v).text;
    if (depth > 8) return nil;
    for (UIView *s in v.subviews) {
        NSString *t = firstText(s, depth + 1);
        if (t) return t;
    }
    return nil;
}
static NSString *clip(NSString *s) {
    if (s.length <= 200) return s ?: @"";
    return [s substringToIndex:[s rangeOfComposedCharacterSequenceAtIndex:200].location];
}
static NSString *labelOf(UIView *v) {
    NSString *t = ownText(v);
    return clip(t.length ? t : firstText(v, 0) ?: v.accessibilityLabel);
}
// Every text, identifier and class inside v and what VoiceOver would say, so a
// row reading "Remove" with "Deletes your account" under it is judged on both.
static const NSUInteger kMostText = 4000, kMostTexts = 200;
typedef struct {
    __unsafe_unretained NSMutableOrderedSet<NSString *> *texts, *ids, *classes;
    BOOL cut;
} Said;
static void say(NSMutableOrderedSet *to, NSString *s) { if (s.length) [to addObject:s]; }
static void hear(UIView *v, int depth, Said *to) {
    if (depth > 40 || to->texts.count > kMostTexts) {
        to->cut = YES;
        return;
    }
    say(to->classes, NSStringFromClass(v.class));
    say(to->texts, v.accessibilityLabel);
    if ([v isKindOfClass:UILabel.class]) say(to->texts, ((UILabel *)v).text);
    if ([v isKindOfClass:UIButton.class]) say(to->texts, ((UIButton *)v).currentTitle);
    if ([v isKindOfClass:UITextField.class]) say(to->texts, ((UITextField *)v).placeholder);
    say(to->ids, v.accessibilityIdentifier);
    for (UIView *s in v.subviews) hear(s, depth + 1, to);
}
static NSString *upTo(NSString *s, NSUInteger most, BOOL *cut) {
    if (s.length <= most) return s ?: @"";
    *cut = YES;
    return [s substringToIndex:[s rangeOfComposedCharacterSequenceAtIndex:most].location];
}

static UISwitch *switchIn(UIView *v, int depth) {
    if ([v isKindOfClass:UISwitch.class]) return (UISwitch *)v;
    if (depth > 6) return nil;
    for (UIView *c in v.subviews) {
        UISwitch *s = switchIn(c, depth + 1);
        if (s) return s;
    }
    return nil;
}
static BOOL isCell(UIView *v) { return [v isKindOfClass:UITableViewCell.class] || [v isKindOfClass:UICollectionViewCell.class]; }
static BOOL inert(UIView *v, NSString *cls) {
    return [cls containsString:@"TitleControl"] || [cls containsString:@"HeaderFooter"] ||
           ([v isKindOfClass:UITextView.class] && !((UITextView *)v).editable) ||
           [v isKindOfClass:UIPageControl.class] || [v isKindOfClass:UISlider.class] ||
           (isCell(v) && switchIn(v, 0)); // the switch itself is the control
}
static BOOL hasTap(UIView *v) {
    for (UIGestureRecognizer *g in v.gestureRecognizers)
        if (g.enabled && g.class == UITapGestureRecognizer.class) return YES;
    return NO;
}
static BOOL isAlertButton(NSString *cls) {
    return [cls containsString:@"InterfaceActionCustomViewRepresentation"] || [cls isEqualToString:@"_UIInterfaceActionRepresentationView"];
}

static BOOL related(UIView *a, UIView *b) { return a && b && ([a isDescendantOfView:b] || [b isDescendantOfView:a]); }

// The control a touch landing on h goes to: the first one from h up to top.
static UIView *taker(UIView *h, UIView *top) {
    for (UIView *u = h; u; u = u.superview)
        if (u == top || [u isKindOfClass:UIControl.class] || isCell(u) || hasTap(u)) return u;
    return nil;
}

// Whether a finger in the middle of v presses v. A card with a button in the
// middle is not pressed there: the button is.
static BOOL reachable(UIView *v, UIWindow *w, CGPoint *at) {
    CGRect r = CGRectIntersection([v convertRect:v.bounds toView:nil], w.bounds);
    if (CGRectIsNull(r) || r.size.width < 8 || r.size.height < 8) return NO;
    CGPoint p = CGPointMake(CGRectGetMidX(r), CGRectGetMidY(r));
    UIView *h = fingerHit(p, w);
    // An alert's buttons are pressed through a recogniser on the view around them.
    BOOL loosely = [v isKindOfClass:UISwitch.class] || isAlertButton(NSStringFromClass(v.class));
    if (loosely ? !related(h, v) : !h || taker(h, v) != v) return NO;
    *at = p;
    return YES;
}

static CGRect elementFrame(id e, UIWindow *w) { return [w convertRect:[e accessibilityFrame] fromCoordinateSpace:w.screen.coordinateSpace]; }
static BOOL elementReachable(CGRect f, UIView *host, UIWindow *w, CGPoint *at, UIView **by) {
    CGPoint p = CGPointMake(CGRectGetMidX(f), CGRectGetMidY(f));
    if (!CGRectContainsPoint(w.bounds, p)) return NO;
    UIView *h = fingerHit(p, w);
    if (!related(h, host)) return NO;
    *at = p;
    *by = [h isDescendantOfView:host] ? taker(h, host) : host;
    return YES;
}

static BOOL animates(CALayer *l) {
    for (NSString *k in l.animationKeys) {
        CAAnimation *a = [l animationForKey:k];
        if (a.repeatCount >= 100 || a.duration >= 5 || isinf(a.repeatDuration)) continue; // a spinner, not a transition
        double length = a.duration * MAX(1, a.repeatCount) * (a.autoreverses ? 2 : 1) / (a.speed > 0 ? a.speed : 1);
        // One left in place after it ended (removedOnCompletion = NO) is not moving.
        if (a.beginTime > 0 && [l convertTime:CACurrentMediaTime() fromLayer:nil] > a.beginTime + length + .05) continue;
        return YES;
    }
    return NO;
}

// A view on screen whose controller is no longer in the hierarchy. After a pop
// the old screen's views stay for a moment under the new top controller, and
// must not be pressed as if they were its own. Some apps also add a
// controller's view without adding the controller, and those views stay for
// good, so the wait is short and once per class.
static const double kLooseMs = 300;
static NSMutableSet<NSString *> *gLooseClasses;
// Where the chain up from the top controller ends. Usually that is the window's
// root, but a presented controller doesn't always name who presented it.
static __weak UIViewController *gTopRoot;
static BOOL attached(UIViewController *v) {
    while (v) {
        UIViewController *up = v.parentViewController ?: v.presentingViewController;
        if (!up) return v == gTopRoot || v.view.window.rootViewController == v;
        v = up;
    }
    return NO;
}
static BOOL leaving(UIViewController *v) {
    static NSMapTable<UIViewController *, NSNumber *> *since;
    if (!since) since = [NSMapTable weakToStrongObjectsMapTable], gLooseClasses = [NSMutableSet set];
    NSString *cls = NSStringFromClass(v.class);
    if ([gLooseClasses containsObject:cls]) return NO;
    double t = nowMs();
    if (![since objectForKey:v]) [since setObject:@(t) forKey:v];
    if (t - [since objectForKey:v].doubleValue < kLooseMs) return YES;
    [gLooseClasses addObject:cls];
    return NO;
}
static UIViewController *looseOwner(UIView *v) {
    for (UIResponder *r = v; r; r = r.nextResponder)
        if ([r isKindOfClass:UIViewController.class]) return attached((UIViewController *)r) ? nil : (UIViewController *)r;
    return nil;
}

// After a pop to a page with nothing to go back to, the navigation bar keeps
// drawing the old back button for a few milliseconds. It must not be read as a
// control of that page. An app may draw one of its own there, so the wait is
// short and once per view.
static BOOL staleBack(UIView *v) {
    static NSMapTable<UIView *, NSNumber *> *since;
    if (![v isKindOfClass:UIControl.class] || ![v.accessibilityIdentifier isEqualToString:@"BackButton"]) return NO;
    UIView *u = v.superview;
    while (u && ![u isKindOfClass:UINavigationBar.class]) u = u.superview;
    UINavigationBar *bar = (UINavigationBar *)u;
    if (!bar || bar.backItem || bar.topItem.leftBarButtonItems.count) return NO;
    if (!since) since = [NSMapTable weakToStrongObjectsMapTable];
    if (![since objectForKey:v]) [since setObject:@(nowMs()) forKey:v];
    return nowMs() - [since objectForKey:v].doubleValue < kLooseMs;
}

typedef struct {
    __unsafe_unretained UIWindow *window;
    __unsafe_unretained NSMutableOrderedSet *loose; // controllers of views left behind
    __unsafe_unretained NSMutableArray *views, *elements, *scrolls;
    uint64_t sig;
    BOOL moving, remote, unlaid;
} Walk;

static void walkElements(id e, UIView *host, Walk *k, int depth) {
    if (depth > 24 || k->elements.count > 1000) return;
    if ([e isKindOfClass:UIView.class] && depth > 0) return; // walked as a view
    if ([e isAccessibilityElement]) {
        if (!CGRectIntersectsRect(elementFrame(e, k->window), k->window.bounds)) return;
        UIAccessibilityTraits t = [e accessibilityTraits];
        k->sig = mix(k->sig, [e accessibilityLabel]);
        if (t & UIAccessibilityTraitToggleButton) k->sig = mix(k->sig, [[e accessibilityValue] description]);
        k->sig = mixInt(k->sig, (t & UIAccessibilityTraitSelected) != 0);
        if (t & UIAccessibilityTraitNotEnabled) return;
        [k->elements addObject:@[ e, host ]];
        return;
    }
    NSArray *kids = [e accessibilityElements];
    if (kids.count) {
        for (id c in kids) walkElements(c, host, k, depth + 1);
        return;
    }
    NSInteger n = [e accessibilityElementCount];
    if (n == NSNotFound || n > 500) return;
    for (NSInteger i = 0; i < n; i++) walkElements([e accessibilityElementAtIndex:i], host, k, depth + 1);
}

static void walk(UIView *v, Walk *k) {
    if (v.hidden || v.alpha < 0.01) return;
    BOOL on = CGRectIntersectsRect([v convertRect:v.bounds toView:nil], k->window.bounds);
    if (!on && v.clipsToBounds) return;
    if (animates(v.layer) || staleBack(v)) k->moving = YES;
    if (v.layer.needsLayout) k->unlaid = YES;
    UIResponder *owner = v.nextResponder;
    if ([owner isKindOfClass:UIViewController.class] && !attached((UIViewController *)owner)) {
        [k->loose addObject:NSStringFromClass(owner.class)];
        if (leaving((UIViewController *)owner)) k->moving = YES;
    }
    NSString *cls = NSStringFromClass(v.class);
    if ([cls containsString:@"RemoteView"] || [cls hasPrefix:@"_UISceneHosting"] || [cls hasPrefix:@"_UISceneLayerHost"]) k->remote = YES;
    if (on) {
        NSString *t = ownText(v);
        UIControl *ctl = [v isKindOfClass:UIControl.class] ? (UIControl *)v : nil;
        if (t.length || ctl || isCell(v)) {
            k->sig = mix(mix(k->sig, cls), t);
            if (ctl) k->sig = mixInt(k->sig, ctl.selected * 3 + ctl.enabled * 5);
            if ([v isKindOfClass:UISwitch.class]) k->sig = mixInt(k->sig, ((UISwitch *)v).on ? 11 : 13);
        }
        if ((ctl.enabled || isCell(v) || hasTap(v) || isAlertButton(cls)) && v.userInteractionEnabled && !inert(v, cls)) [k->views addObject:v];
        if ([cls containsString:@"HostingView"]) walkElements(v, v, k, 0);
        if ([v isKindOfClass:UIScrollView.class] && ![v isKindOfClass:UITextView.class] && ((UIScrollView *)v).scrollEnabled) {
            UIScrollView *s = (UIScrollView *)v;
            CGFloat end = s.contentSize.height + s.adjustedContentInset.bottom - s.bounds.size.height;
            if (end - s.contentOffset.y > 40 && s.bounds.size.height > 200) [k->scrolls addObject:s];
        }
    }
    if ([v isKindOfClass:WKWebView.class]) return;
    for (UIView *c in v.subviews) walk(c, k);
}

static UIViewController *topController(void) {
    UIWindow *w = appWindows().firstObject;
    UIViewController *v = w.rootViewController;
    while (v) {
        UIViewController *next = nil;
        if (v.presentedViewController && !v.presentedViewController.isBeingDismissed) next = v.presentedViewController;
        else if ([v isKindOfClass:UINavigationController.class]) next = ((UINavigationController *)v).topViewController;
        else if ([v isKindOfClass:UITabBarController.class]) next = ((UITabBarController *)v).selectedViewController;
        if (!next)
            for (UIViewController *c in v.childViewControllers)
                if (c.isViewLoaded && c.view.window && !c.view.hidden && c.view.bounds.size.height > .8 * w.bounds.size.height) next = c;
        if (!next) break;
        v = next;
    }
    UIViewController *root = v, *up;
    while ((up = root.parentViewController ?: root.presentingViewController)) root = up;
    gTopRoot = root;
    return v;
}

static void collectVisible(UIViewController *v, NSMutableOrderedSet *names, NSMutableArray *alerts) {
    if (!v) return;
    if (v.isViewLoaded && v.view.window && !v.view.hidden) {
        [names addObject:NSStringFromClass(v.class)];
        if ([v isKindOfClass:UIAlertController.class]) [alerts addObject:v];
    }
    for (UIViewController *c in v.childViewControllers) collectVisible(c, names, alerts);
    if (v.presentedViewController.presentingViewController == v) collectVisible(v.presentedViewController, names, alerts);
}

static BOOL controllersMoving(UIViewController *top) {
    for (UIViewController *v = top; v; v = v.parentViewController ?: v.presentingViewController) {
        if (v.transitionCoordinator || v.isBeingPresented || v.isBeingDismissed || v.isMovingToParentViewController) return YES;
        UINavigationController *n = v.navigationController;
        if (n && !n.navigationBarHidden && n.navigationBar.topItem != n.topViewController.navigationItem) return YES;
    }
    return NO;
}

static NSString *numbered(NSCountedSet *seen, NSString *cls, NSString *label) {
    NSString *base = [NSString stringWithFormat:@"%@|%@", cls, label];
    [seen addObject:base];
    return [NSString stringWithFormat:@"%@#%lu", base, (unsigned long)[seen countForObject:base]];
}

static NSString *identOf(id e) { return [e respondsToSelector:@selector(accessibilityIdentifier)] ? [e accessibilityIdentifier] : nil; }

// Adds what these views and elements say to what a is judged on.
static void judge(Act *a, NSArray<UIView *> *views, NSArray *elements) {
    NSMutableOrderedSet *texts = [NSMutableOrderedSet orderedSet], *ids = [NSMutableOrderedSet orderedSetWithArray:a.ids ?: @[]],
                        *classes = [NSMutableOrderedSet orderedSetWithArray:a.classes ?: @[]];
    say(texts, a.spoken);
    Said to = {texts, ids, classes, a.cut};
    for (UIView *v in views) {
        hear(v, 0, &to);
        if (switchIn(v, 0)) a.kind = @"switch"; // pressing a card may flip the switch in it
    }
    for (id e in elements) {
        say(texts, [e accessibilityLabel]);
        say(ids, identOf(e));
        if ([e accessibilityTraits] & UIAccessibilityTraitToggleButton) a.kind = @"switch";
    }
    BOOL cut = to.cut;
    a.spoken = upTo([texts.array componentsJoinedByString:@" "], kMostText, &cut);
    a.ids = ids.array, a.classes = classes.array, a.cut = cut;
}

// Asking what a finger would land on is the slow part, most of all in SwiftUI.
// With only, it is asked for that control and no other is read.
static Snap *readTree(BOOL controls, Act *only) {
    Snap *s = [Snap new];
    s.acts = [NSMutableArray array];
    s.top = topController();
    s.controller = NSStringFromClass(s.top.class) ?: @"";
    s.moving = controllersMoving(s.top) || animationsPending();
    if (s.moving && !controls) return s;

    gFront = controls ? frontToBack() : nil;
    uint64_t sig = mix(kSeed, s.controller);
    NSMutableArray *scrolls = [NSMutableArray array];
    NSMutableOrderedSet *loose = [NSMutableOrderedSet orderedSet];
    // Numbered across windows, so a name is unique in the observation.
    NSCountedSet *seen = [NSCountedSet set];
    for (UIWindow *w in appWindows()) {
        NSMutableArray *views = [NSMutableArray array], *elements = [NSMutableArray array];
        Walk k = {w, loose, views, elements, scrolls, sig, NO, NO, NO};
        walk(w, &k);
        sig = k.sig;
        s.moving |= k.moving;
        s.unlaid |= k.unlaid;
        s.remote |= k.remote;
        if (!controls) continue;
        for (UIView *v in views) {
            CGPoint p;
            if (only && v != only.view) continue;
            if ([v isKindOfClass:UIControl.class] && !((UIControl *)v).enabled) continue;
            if (!reachable(v, w, &p)) continue;
            NSString *cls = NSStringFromClass(v.class);
            // A tap recogniser on most of the screen dismisses a keyboard; it isn't a control.
            if (![v isKindOfClass:UIControl.class] && !isCell(v) && ![cls containsString:@"Dimming"] &&
                v.bounds.size.width * v.bounds.size.height > .5 * w.bounds.size.width * w.bounds.size.height) continue;
            Act *a = [Act new];
            a.kind = @"view";
            a.view = v, a.window = w, a.point = p, a.cls = cls, a.ident = clip(v.accessibilityIdentifier);
            a.frame = [v convertRect:v.bounds toView:nil];
            a.label = labelOf(v);
            judge(a, @[ v ], @[]);
            a.name = numbered(seen, cls, a.label);
            [s.acts addObject:a];
        }
        NSUInteger viewActs = s.acts.count;
        for (NSArray *e in elements) {
            CGRect f = elementFrame(e[0], w);
            UIAccessibilityTraits t = [e[0] accessibilityTraits];
            BOOL big = f.size.width * f.size.height > .5 * w.bounds.size.width * w.bounds.size.height;
            NSString *label = clip([e[0] accessibilityLabel]);
            // What accessibility says about the spot a view is pressed at is said
            // about that view: a SwiftUI list row is a cell and an element, and
            // only the element has the identifier.
            Act *twin = nil;
            CGPoint mid = CGPointMake(CGRectGetMidX(f), CGRectGetMidY(f));
            for (NSUInteger i = 0; i < viewActs; i++) {
                Act *b = s.acts[i];
                if (b.window != w) continue;
                BOOL same = hypot(b.point.x - mid.x, b.point.y - mid.y) < 12;
                if (same && !twin) twin = b;
                if (same || (!big && CGRectContainsPoint(f, b.point))) judge(b, @[], @[ e[0] ]);
            }
            if (!(t & (UIAccessibilityTraitButton | UIAccessibilityTraitLink | UIAccessibilityTraitTabBar | UIAccessibilityTraitToggleButton))) continue;
            if (only && !twin && !(only.element && e[1] == only.host && (e[0] == only.element || CGRectEqualToRect(f, only.frame)))) continue;
            CGPoint p;
            UIView *by;
            if (!elementReachable(f, e[1], w, &p, &by)) continue;
            NSString *ident = clip(identOf(e[0]));
            if (twin) { // press the view, and name a cell after its content
                if (isCell(twin.view)) twin.name = numbered(seen, @"cell", label);
                if (!twin.ident.length) twin.ident = ident;
                continue;
            }
            Act *a = [Act new];
            a.kind = @"element";
            a.element = e[0], a.host = e[1], a.window = w, a.point = p, a.cls = @"AX", a.ident = ident;
            a.frame = f, a.label = label;
            judge(a, by == e[1] ? @[] : @[ by ], @[ e[0] ]); // a touch would go to by
            a.name = numbered(seen, @"AX", label);
            [s.acts addObject:a];
        }
    }
    s.sig = sig;
    if (!controls) return s;

    for (UIScrollView *v in scrolls) {
        if ((only && v != only.view) || !scrollReachable(v, v.window)) continue;
        Act *a = [Act new];
        a.kind = @"scroll", a.view = v, a.window = v.window, a.cls = NSStringFromClass(v.class);
        a.ident = clip(v.accessibilityIdentifier), a.label = @"", a.spoken = @"";
        a.ids = a.ident.length ? @[ v.accessibilityIdentifier ] : @[];
        a.frame = [v convertRect:v.bounds toView:nil];
        int page = v.contentOffset.y / MAX(1, v.bounds.size.height * .7) + .5;
        a.name = numbered(seen, @"SCROLL", [NSString stringWithFormat:@"%@ p%d", a.cls, page]);
        [s.acts addObject:a];
    }
    gFront = nil;
    NSMutableOrderedSet *names = [NSMutableOrderedSet orderedSet];
    NSMutableArray<UIAlertController *> *alerts = [NSMutableArray array];
    for (UIWindow *w in appWindows()) collectVisible(w.rootViewController, names, alerts);
    [names unionOrderedSet:loose];
    // UIKit takes an alert's view off screen while iOS shows a prompt of its own.
    if (!alerts.count && [s.top isKindOfClass:UIAlertController.class]) [alerts addObject:(UIAlertController *)s.top];
    s.visible = names.array;
    BOOL cut = NO;
    if (alerts.count) s.alert = upTo([NSString stringWithFormat:@"%@ %@", alerts.lastObject.title ?: @"", alerts.lastObject.message ?: @""], kMostText, &cut);
    s.alertCut = cut;
    for (UIAlertController *c in alerts)
        for (UIAlertAction *x in c.actions)
            for (Act *a in s.acts)
                if (x.style == UIAlertActionStyleDestructive && [clip(x.title) isEqualToString:a.label]) a.destructive = YES;
    for (UIViewController *v = s.top; v && !s.sheet; v = v.parentViewController)
        s.sheet = v.presentingViewController != nil && ![s.top isKindOfClass:UIAlertController.class];
    return s;
}

Snap *snapshot(BOOL controls) { return readTree(controls, nil); }

static BOOL same(NSObject *a, NSObject *b) { return a == b || [a isEqual:b]; }

// A control's name without its number among those with the same one.
static NSString *unnumbered(NSString *name) { return [name substringToIndex:[name rangeOfString:@"#" options:NSBackwardsSearch].location]; }

// A control reported earlier, as it is now, or nil when it is no longer what
// was judged. The app kept running while the answer was on its way: a row may be
// another row, and a button may say something else.
//
// Reading the one control leaves its number unknown. With numbers set, because
// the app file may forbid one, everything is read and the number has to match.
Act *stillThere(Snap *shown, Act *a, BOOL numbers) {
    Snap *s = readTree(YES, numbers ? nil : a);
    if (!s.top || s.top != shown.top || s.remote != shown.remote || !same(s.alert, shown.alert) || s.alertCut != shown.alertCut || !same(s.visible, shown.visible)) return nil;
    for (Act *b in s.acts) {
        if (numbers ? ![b.name isEqualToString:a.name] : ![unnumbered(b.name) isEqualToString:unnumbered(a.name)]) continue;
        // SwiftUI may make a new element for the same button.
        BOOL one = a.element ? b.host == a.host && (b.element == a.element || CGRectEqualToRect(b.frame, a.frame)) : b.view == a.view;
        if (!one || b.window != a.window || !same(b.kind, a.kind) || !same(b.cls, a.cls) || !same(b.ident, a.ident) || !same(b.label, a.label) ||
            !same(b.spoken, a.spoken) || !same(b.ids, a.ids) || !same(b.classes, a.classes) || b.destructive != a.destructive || b.cut != a.cut) return nil;
        UIViewController *loose = looseOwner(b.element ? b.host : b.view);
        return loose && leaving(loose) ? nil : b;
    }
    return nil;
}
