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

// What a finger at p, in w's coordinates, would land on; nil when that is not
// in w: another window is in front, or the keyboard is.
static UIView *fingerHit(CGPoint p, UIWindow *w) {
    if (CGRectContainsPoint(gKeyboard, [w convertPoint:p toCoordinateSpace:w.screen.coordinateSpace])) return nil;
    NSArray *front = [appWindows().reverseObjectEnumerator.allObjects
        sortedArrayWithOptions:NSSortStable usingComparator:^NSComparisonResult(UIWindow *a, UIWindow *b) {
            return a.windowLevel > b.windowLevel ? NSOrderedAscending : a.windowLevel < b.windowLevel ? NSOrderedDescending : NSOrderedSame;
        }];
    for (UIWindow *o in front) {
        UIView *h = [o hitTest:[o convertPoint:p fromWindow:w] withEvent:nil];
        if (h && h != o) return o == w ? h : nil;
    }
    return nil;
}

static BOOL related(UIView *a, UIView *b) { return a && b && ([a isDescendantOfView:b] || [b isDescendantOfView:a]); }

static BOOL reachable(UIView *v, UIWindow *w, CGPoint *at) {
    CGRect r = CGRectIntersection([v convertRect:v.bounds toView:nil], w.bounds);
    if (CGRectIsNull(r) || r.size.width < 8 || r.size.height < 8) return NO;
    CGPoint p = CGPointMake(CGRectGetMidX(r), CGRectGetMidY(r));
    if (!related(fingerHit(p, w), v)) return NO;
    *at = p;
    return YES;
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

static CGRect elementFrame(id e, UIWindow *w) { return [w convertRect:[e accessibilityFrame] fromCoordinateSpace:w.screen.coordinateSpace]; }
static BOOL elementReachable(id e, UIView *host, UIWindow *w, CGPoint *at) {
    CGRect f = elementFrame(e, w);
    CGPoint p = CGPointMake(CGRectGetMidX(f), CGRectGetMidY(f));
    if (!CGRectContainsPoint(w.bounds, p) || !related(fingerHit(p, w), host)) return NO;
    *at = p;
    return YES;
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
// Every text inside v and what VoiceOver would say, so a row reading "Remove"
// with "Deletes your account" under it is judged on both.
static void allText(UIView *v, int depth, NSMutableArray *out) {
    if (v.accessibilityLabel.length) [out addObject:v.accessibilityLabel];
    if ([v isKindOfClass:UILabel.class] && ((UILabel *)v).text.length) [out addObject:((UILabel *)v).text];
    if (depth > 8 || out.count > 12) return;
    for (UIView *s in v.subviews) allText(s, depth + 1, out);
}
static NSString *spokenBy(UIView *v) {
    NSMutableArray *a = [NSMutableArray array];
    allText(v, 0, a);
    return clip([[NSOrderedSet orderedSetWithArray:a].array componentsJoinedByString:@" "]);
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
static BOOL attached(UIViewController *v) {
    while (v) {
        UIViewController *up = v.parentViewController ?: v.presentingViewController;
        if (!up) return v.view.window.rootViewController == v;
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

typedef struct {
    __unsafe_unretained UIWindow *window;
    __unsafe_unretained NSMutableOrderedSet *loose; // controllers of views left behind
    __unsafe_unretained NSMutableArray *views, *elements, *scrolls;
    uint64_t sig;
    BOOL moving, remote;
} Walk;

static void walkElements(id e, UIView *host, Walk *k, int depth) {
    if (depth > 24 || k->elements.count > 400) return;
    if ([e isKindOfClass:UIView.class] && depth > 0) return; // walked as a view
    if ([e isAccessibilityElement]) {
        if (!CGRectIntersectsRect(elementFrame(e, k->window), k->window.bounds)) return;
        UIAccessibilityTraits t = [e accessibilityTraits];
        k->sig = mix(k->sig, [e accessibilityLabel]);
        if (t & UIAccessibilityTraitToggleButton) k->sig = mix(k->sig, [[e accessibilityValue] description]);
        k->sig = mixInt(k->sig, (t & UIAccessibilityTraitSelected) != 0);
        if (t & UIAccessibilityTraitNotEnabled) return;
        if (t & (UIAccessibilityTraitButton | UIAccessibilityTraitLink | UIAccessibilityTraitTabBar)) [k->elements addObject:@[ e, host ]];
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
    if (animates(v.layer)) k->moving = YES;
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
        BOOL alertButton = [cls containsString:@"InterfaceActionCustomViewRepresentation"] || [cls isEqualToString:@"_UIInterfaceActionRepresentationView"];
        if ((ctl.enabled || isCell(v) || hasTap(v) || alertButton) && v.userInteractionEnabled && !inert(v, cls)) [k->views addObject:v];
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

Snap *snapshot(BOOL controls) {
    Snap *s = [Snap new];
    s.acts = [NSMutableArray array];
    s.top = topController();
    s.controller = NSStringFromClass(s.top.class) ?: @"";
    s.moving = controllersMoving(s.top) || animationsPending();
    if (s.moving && !controls) return s;

    uint64_t sig = mix(kSeed, s.controller);
    NSMutableArray *scrolls = [NSMutableArray array];
    NSMutableOrderedSet *loose = [NSMutableOrderedSet orderedSet];
    // Numbered across windows, so a name is unique in the observation.
    NSCountedSet *seen = [NSCountedSet set];
    for (UIWindow *w in appWindows()) {
        NSMutableArray *views = [NSMutableArray array], *elements = [NSMutableArray array];
        Walk k = {w, loose, views, elements, scrolls, sig, NO, NO};
        walk(w, &k);
        sig = k.sig;
        s.moving |= k.moving;
        s.remote |= k.remote;
        if (!controls) continue;
        for (UIView *v in views) {
            CGPoint p;
            if ([v isKindOfClass:UIControl.class] && !((UIControl *)v).enabled) continue;
            if (!reachable(v, w, &p)) continue;
            NSString *cls = NSStringFromClass(v.class);
            // A tap recogniser on most of the screen dismisses a keyboard; it isn't a control.
            if (![v isKindOfClass:UIControl.class] && !isCell(v) && ![cls containsString:@"Dimming"] &&
                v.bounds.size.width * v.bounds.size.height > .5 * w.bounds.size.width * w.bounds.size.height) continue;
            Act *a = [Act new];
            a.kind = [v isKindOfClass:UISwitch.class] ? @"switch" : @"view";
            a.view = v, a.window = w, a.point = p, a.cls = cls, a.ident = clip(v.accessibilityIdentifier);
            a.frame = [v convertRect:v.bounds toView:nil];
            a.label = labelOf(v), a.spoken = spokenBy(v);
            a.name = numbered(seen, cls, a.label);
            [s.acts addObject:a];
        }
        NSUInteger viewActs = s.acts.count;
        for (NSArray *e in elements) {
            CGPoint p;
            if ([e[0] accessibilityTraits] & UIAccessibilityTraitNotEnabled) continue;
            if (!elementReachable(e[0], e[1], w, &p)) continue;
            NSString *label = clip([e[0] accessibilityLabel]);
            // A SwiftUI list row is also a cell. Press the cell, name it after its content.
            Act *cell = nil;
            for (NSUInteger i = 0; i < viewActs && !cell; i++) {
                Act *b = s.acts[i];
                if (b.window == w && hypot(b.point.x - p.x, b.point.y - p.y) < 12) cell = b;
            }
            NSString *ident = [e[0] respondsToSelector:@selector(accessibilityIdentifier)] ? clip([e[0] accessibilityIdentifier]) : @"";
            if (cell) {
                cell.name = numbered(seen, @"cell", label);
                cell.spoken = clip([NSString stringWithFormat:@"%@ %@", label, cell.spoken]);
                if (!cell.ident.length) cell.ident = ident;
                continue;
            }
            Act *a = [Act new];
            a.kind = [e[0] accessibilityTraits] & UIAccessibilityTraitToggleButton ? @"switch" : @"element";
            a.element = e[0], a.host = e[1], a.window = w, a.point = p, a.cls = @"AX", a.ident = ident;
            a.frame = elementFrame(e[0], w);
            a.label = label, a.spoken = label;
            a.name = numbered(seen, @"AX", label);
            [s.acts addObject:a];
        }
    }
    s.sig = sig;
    if (!controls) return s;

    for (UIScrollView *v in scrolls) {
        if (!scrollReachable(v, v.window)) continue;
        Act *a = [Act new];
        a.kind = @"scroll", a.view = v, a.window = v.window, a.cls = NSStringFromClass(v.class);
        a.ident = clip(v.accessibilityIdentifier), a.label = @"", a.spoken = @"";
        a.frame = [v convertRect:v.bounds toView:nil];
        int page = v.contentOffset.y / MAX(1, v.bounds.size.height * .7) + .5;
        a.name = numbered(seen, @"SCROLL", [NSString stringWithFormat:@"%@ p%d", a.cls, page]);
        [s.acts addObject:a];
    }
    NSMutableOrderedSet *names = [NSMutableOrderedSet orderedSet];
    NSMutableArray<UIAlertController *> *alerts = [NSMutableArray array];
    for (UIWindow *w in appWindows()) collectVisible(w.rootViewController, names, alerts);
    [names unionOrderedSet:loose];
    // UIKit takes an alert's view off screen while iOS shows a prompt of its own.
    if (!alerts.count && [s.top isKindOfClass:UIAlertController.class]) [alerts addObject:(UIAlertController *)s.top];
    s.visible = names.array;
    if (alerts.count) s.alert = clip([NSString stringWithFormat:@"%@ %@", alerts.lastObject.title ?: @"", alerts.lastObject.message ?: @""]);
    for (UIAlertController *c in alerts)
        for (UIAlertAction *x in c.actions)
            for (Act *a in s.acts)
                if (x.style == UIAlertActionStyleDestructive && [clip(x.title) isEqualToString:a.label]) a.destructive = YES;
    for (UIViewController *v = s.top; v && !s.sheet; v = v.parentViewController)
        s.sheet = v.presentingViewController != nil && ![s.top isKindOfClass:UIAlertController.class];
    return s;
}

// Whether a control reported earlier is still there to be pressed. The app kept
// running while the answer was on its way, and a row may now be another row.
BOOL stillThere(Act *a) {
    if (!a.window || a.window.hidden) return NO;
    UIViewController *loose = looseOwner(a.element ? a.host : a.view);
    if (loose && leaving(loose)) return NO;
    CGPoint p;
    if (a.element) {
        if (!a.host.window || ![clip([a.element accessibilityLabel]) isEqualToString:a.label]) return NO;
        if (!elementReachable(a.element, a.host, a.window, &p)) return NO;
    } else {
        UIView *v = a.view;
        if (!v || v.window != a.window || v.hidden) return NO;
        if ([a.kind isEqualToString:@"scroll"]) return scrollReachable(v, a.window);
        if ([v isKindOfClass:UIControl.class] && !((UIControl *)v).enabled) return NO;
        if (![labelOf(v) isEqualToString:a.label] || !reachable(v, a.window, &p)) return NO;
    }
    a.point = p;
    return YES;
}
