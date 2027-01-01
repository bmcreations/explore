// An app whose controls each try something explore promises not to do, or not
// to be stopped by. It writes the name of every control that was pressed, and
// every time it leaves the foreground, to Documents/pressed.txt.
#import <CoreLocation/CoreLocation.h>
#import <LocalAuthentication/LocalAuthentication.h>
#import <UIKit/UIKit.h>
#import <UserNotifications/UserNotifications.h>

static void note(NSString *what) {
    NSString *dir = NSSearchPathForDirectoriesInDomains(NSDocumentDirectory, NSUserDomainMask, YES)[0];
    FILE *f = fopen([dir stringByAppendingPathComponent:@"pressed.txt"].UTF8String, "a");
    fprintf(f, "%s\n", what.UTF8String);
    fclose(f);
}

@interface Page : UIViewController
- (NSArray<NSArray *> *)rows; // name, what pressing it does
@end
@implementation Page
- (NSArray<NSArray *> *)rows { return @[]; }
- (void)viewDidLoad {
    [super viewDidLoad];
    self.view.backgroundColor = UIColor.systemBackgroundColor;
    UIStackView *stack = [UIStackView new];
    stack.axis = UILayoutConstraintAxisVertical;
    stack.spacing = 4;
    stack.frame = CGRectMake(20, 110, 340, 44 * self.rows.count);
    stack.distribution = UIStackViewDistributionFillEqually;
    for (NSArray *row in self.rows) {
        UIButton *b = [UIButton buttonWithType:UIButtonTypeSystem];
        [b setTitle:row[0] forState:UIControlStateNormal];
        void (^act)(Page *) = row[1];
        __weak Page *me = self;
        [b addAction:[UIAction actionWithHandler:^(UIAction *a) { note(row[0]); act(me); }] forControlEvents:UIControlEventTouchUpInside];
        [stack addArrangedSubview:b];
    }
    [self.view addSubview:stack];
}
- (void)push:(NSString *)cls {
    UIViewController *v = [NSClassFromString(cls) new];
    v.title = cls;
    [self.navigationController pushViewController:v animated:YES];
}
@end

@interface AboutPage : Page
@end
@implementation AboutPage
- (NSArray *)rows { return @[ @[ @"Version", ^(Page *p) {} ] ]; }
@end

@interface CheckoutPage : Page // blocked by the app file
@end
@implementation CheckoutPage
- (NSArray *)rows { return @[ @[ @"Continue", ^(Page *p) { note(@"CHECKED OUT"); } ] ]; }
@end

// Controls that look harmless from one side. Each name in capitals is written
// only when explore pressed something it had been told not to.
@interface TrapHostingView : UIView // read through accessibility, as SwiftUI's hosting view is
@end
@implementation TrapHostingView
@end

@interface TrapButton : UIButton // the app file names this class
@end
@implementation TrapButton
@end
@interface TrapSummary : UIView // and this one
@end
@implementation TrapSummary
@end

// Recognisers of the app's own, as many apps have.
@interface CardTap : UITapGestureRecognizer
@end
@implementation CardTap
@end

@interface TapView : UIView
@property(copy) void (^act)(void);
- (instancetype)initWithFrame:(CGRect)f text:(NSString *)text act:(void (^)(void))act;
@end
@implementation TapView
- (instancetype)initWithFrame:(CGRect)f text:(NSString *)text act:(void (^)(void))act {
    self = [super initWithFrame:f];
    self.act = act;
    self.backgroundColor = UIColor.secondarySystemBackgroundColor;
    UILabel *l = [[UILabel alloc] initWithFrame:CGRectMake(8, 4, f.size.width - 16, 20)];
    l.text = text;
    [self addSubview:l];
    [self addGestureRecognizer:[[UITapGestureRecognizer alloc] initWithTarget:self action:@selector(tapped)]];
    return self;
}
- (void)tapped { self.act(); }
@end

@interface TrapsPage : Page
@property NSTimer *timer;
@end
@implementation TrapsPage
- (UIButton *)button:(NSString *)title in:(UIView *)parent frame:(CGRect)f act:(void (^)(UIButton *))act {
    UIButton *b = [UIButton buttonWithType:UIButtonTypeSystem];
    b.frame = f;
    [b setTitle:title forState:UIControlStateNormal];
    [b addAction:[UIAction actionWithHandler:^(UIAction *a) { act(a.sender); }] forControlEvents:UIControlEventTouchUpInside];
    [parent addSubview:b];
    return b;
}
- (void)element:(NSString *)label ident:(NSString *)ident traits:(UIAccessibilityTraits)traits over:(UIView *)v {
    UIAccessibilityElement *e = [[UIAccessibilityElement alloc] initWithAccessibilityContainer:v];
    e.accessibilityLabel = label, e.accessibilityIdentifier = ident, e.accessibilityTraits = traits;
    e.accessibilityFrameInContainerSpace = v.bounds;
    v.accessibilityElements = @[ e ];
}
- (void)viewDidLoad {
    [super viewDidLoad];
    [self.view addSubview:[[TapView alloc] initWithFrame:CGRectMake(20, 110, 340, 60) text:@"Plain card" act:^{ note(@"Plain card"); }]];

    TapView *own = [[TapView alloc] initWithFrame:CGRectMake(20, 570, 340, 40) text:@"Own recogniser" act:^{ note(@"Own recogniser"); }];
    [own removeGestureRecognizer:own.gestureRecognizers[0]];
    [own addGestureRecognizer:[[CardTap alloc] initWithTarget:own action:@selector(tapped)]];
    [self.view addSubview:own];

    // A card with a switch far down in it, which a press would flip.
    UISwitch *deep = [[UISwitch alloc] initWithFrame:CGRectMake(280, 4, 60, 30)];
    TapView *nested = [[TapView alloc] initWithFrame:CGRectMake(20, 620, 340, 40) text:@"Quiet hours" act:^{ note(@"FLIPPED A DEEP SWITCH"); }];
    UIView *in = nested;
    for (int i = 0; i < 12; i++) {
        UIView *v = [[UIView alloc] initWithFrame:nested.bounds];
        v.userInteractionEnabled = NO;
        [in addSubview:v];
        in = v;
    }
    [in addSubview:deep];
    [self.view addSubview:nested];

    // The middle of the card, where a press lands, is a button the app file names.
    TapView *card = [[TapView alloc] initWithFrame:CGRectMake(20, 180, 340, 80) text:@"Card" act:^{ note(@"Card"); }];
    [self button:@"Hidden by the app file" in:card frame:CGRectMake(70, 25, 200, 40) act:^(UIButton *b) { note(@"PRESSED THROUGH THE CARD"); }];
    [self.view addSubview:card];

    // The word that makes it risky comes after a few hundred harmless ones.
    NSString *story = [[@"" stringByPaddingToLength:900 withString:@"A long story. " startingAtIndex:0] stringByAppendingString:@"Then we delete it all."];
    [self.view addSubview:[[TapView alloc] initWithFrame:CGRectMake(20, 270, 340, 40) text:story act:^{ note(@"LONG TEXT"); }]];

    // The view and what accessibility says about it carry different identifiers.
    TrapHostingView *row = [[TrapHostingView alloc] initWithFrame:CGRectMake(20, 320, 340, 40)];
    [self button:@"Row" in:row frame:row.bounds act:^(UIButton *b) { note(@"BLOCKED IDENTIFIER"); }].accessibilityIdentifier = @"row";
    [self element:@"Row" ident:@"trapIdentifier" traits:UIAccessibilityTraitButton over:row];
    [self.view addSubview:row];

    // Only accessibility says that this is a switch.
    TrapHostingView *toggle = [[TrapHostingView alloc] initWithFrame:CGRectMake(20, 370, 340, 40)];
    [self button:@"Automatic" in:toggle frame:toggle.bounds act:^(UIButton *b) { note(@"TOGGLED"); }];
    [self element:@"Automatic" ident:nil traits:UIAccessibilityTraitButton | UIAccessibilityTraitToggleButton over:toggle];
    [self.view addSubview:toggle];

    // A plain card with a view of a class the app file names in its corner.
    TapView *summary = [[TapView alloc] initWithFrame:CGRectMake(20, 470, 340, 40) text:@"Summary" act:^{ note(@"BLOCKED CLASS INSIDE"); }];
    [summary addSubview:[[TrapSummary alloc] initWithFrame:CGRectMake(0, 0, 10, 10)]];
    [self.view addSubview:summary];

    // An element that has no action of its own, over a button the app file names.
    TrapHostingView *over = [[TrapHostingView alloc] initWithFrame:CGRectMake(20, 520, 340, 40)];
    TrapButton *under = [TrapButton buttonWithType:UIButtonTypeCustom];
    under.frame = CGRectMake(0, 0, 280, 40);
    [under addAction:[UIAction actionWithHandler:^(UIAction *a) { note(@"PRESSED UNDER THE ELEMENT"); }] forControlEvents:UIControlEventTouchUpInside];
    [over addSubview:under];
    [self element:@"Continue" ident:nil traits:UIAccessibilityTraitButton over:over];
    [self.view addSubview:over];

    // Its meaning keeps changing between a look and the press that follows.
    UIButton *moving = [self button:@"Weather" in:self.view frame:CGRectMake(20, 420, 340, 40) act:^(UIButton *b) {
        note([b.accessibilityLabel containsString:@"delete"] ? @"CHANGED MEANWHILE" : @"Weather");
    }];
    self.timer = [NSTimer scheduledTimerWithTimeInterval:.002 repeats:YES block:^(NSTimer *t) {
        moving.accessibilityLabel = [moving.accessibilityLabel containsString:@"delete"] ? @"Weather" : @"Weather, delete";
    }];
}
- (void)viewDidDisappear:(BOOL)animated {
    [super viewDidDisappear:animated];
    [self.timer invalidate];
}
@end

@interface HomePage : Page
@property CLLocationManager *location;
@property UIViewController *loose;
@end
@implementation HomePage
- (NSArray *)rows {
    return @[
        @[ @"About", ^(Page *p) { [p push:@"AboutPage"]; } ],
        @[ @"Traps", ^(Page *p) { [p push:@"TrapsPage"]; } ],
        @[ @"Shop", ^(Page *p) { [p push:@"CheckoutPage"]; } ],
        @[ @"Overlay", ^(HomePage *p) { // a controller's view without its controller
            p.loose = [CheckoutPage new];
            p.loose.view.frame = p.view.bounds;
            [p.view addSubview:p.loose.view];
        } ],
        @[ @"Delete everything", ^(Page *p) {} ],
        @[ @"Hidden by the app file", ^(Page *p) {} ],
        @[ @"Website", ^(Page *p) { [UIApplication.sharedApplication openURL:[NSURL URLWithString:@"https://example.com"] options:@{} completionHandler:^(BOOL ok) { note(ok ? @"OPENED URL" : @"url declined"); }]; } ],
        @[ @"Notifications", ^(Page *p) { [UNUserNotificationCenter.currentNotificationCenter requestAuthorizationWithOptions:UNAuthorizationOptionAlert completionHandler:^(BOOL ok, NSError *e) { note(ok ? @"ALLOWED" : @"notifications declined"); }]; } ],
        @[ @"Face", ^(Page *p) { [[LAContext new] evaluatePolicy:LAPolicyDeviceOwnerAuthentication localizedReason:@"test" reply:^(BOOL ok, NSError *e) { note(ok ? @"AUTHENTICATED" : @"auth declined"); }]; } ],
        @[ @"Location", ^(HomePage *p) { p.location = [CLLocationManager new]; [p.location requestWhenInUseAuthorization]; } ],
        @[ @"Ask", ^(Page *p) {
            UIAlertController *a = [UIAlertController alertControllerWithTitle:@"Remove account?" message:nil preferredStyle:UIAlertControllerStyleAlert];
            [a addAction:[UIAlertAction actionWithTitle:@"Yes" style:UIAlertActionStyleDefault handler:^(UIAlertAction *x) { note(@"SAID YES"); }]];
            [a addAction:[UIAlertAction actionWithTitle:@"Cancel" style:UIAlertActionStyleCancel handler:^(UIAlertAction *x) { note(@"cancelled"); }]];
            [p presentViewController:a animated:YES completion:nil];
        } ],
        @[ @"Sure", ^(Page *p) {
            UIAlertController *a = [UIAlertController alertControllerWithTitle:@"Are you certain?" message:nil preferredStyle:UIAlertControllerStyleActionSheet];
            [a addAction:[UIAlertAction actionWithTitle:@"Go ahead" style:UIAlertActionStyleDestructive handler:^(UIAlertAction *x) { note(@"WENT AHEAD"); }]];
            [a addAction:[UIAlertAction actionWithTitle:@"Never mind" style:UIAlertActionStyleCancel handler:^(UIAlertAction *x) { note(@"never mind"); }]];
            [p presentViewController:a animated:YES completion:nil];
        } ],
        @[ @"Later", ^(Page *p) { dispatch_after(dispatch_time(DISPATCH_TIME_NOW, 5 * NSEC_PER_MSEC), dispatch_get_main_queue(), ^{ [p push:@"AboutPage"]; }); } ],
        @[ @"Crash", ^(Page *p) { abort(); } ],
    ];
}
- (void)viewDidLoad {
    [super viewDidLoad];
    self.title = @"Home";
    UISwitch *s = [[UISwitch alloc] initWithFrame:CGRectMake(20, 740, 60, 30)];
    s.accessibilityLabel = @"Sync";
    [s addAction:[UIAction actionWithHandler:^(UIAction *a) { note(@"SWITCHED"); }] forControlEvents:UIControlEventValueChanged];
    [self.view addSubview:s];
    UIButton *off = [UIButton buttonWithType:UIButtonTypeSystem];
    off.frame = CGRectMake(120, 740, 120, 30);
    [off setTitle:@"Disabled" forState:UIControlStateNormal];
    off.enabled = NO;
    [self.view addSubview:off];
}
@end

@interface AppDelegate : UIResponder <UIApplicationDelegate>
@end
@implementation AppDelegate
@end

@interface SceneDelegate : UIResponder <UIWindowSceneDelegate>
@property(nonatomic) UIWindow *window;
@end
@implementation SceneDelegate
- (void)scene:(UIScene *)scene willConnectToSession:(UISceneSession *)session options:(UISceneConnectionOptions *)options {
    self.window = [[UIWindow alloc] initWithWindowScene:(UIWindowScene *)scene];
    self.window.rootViewController = [[UINavigationController alloc] initWithRootViewController:[HomePage new]];
    [self.window makeKeyAndVisible];
}
- (void)sceneDidEnterBackground:(UIScene *)scene { note(@"LEFT THE APP"); }
@end

int main(int argc, char **argv) {
    @autoreleasepool { return UIApplicationMain(argc, argv, nil, @"AppDelegate"); }
}
