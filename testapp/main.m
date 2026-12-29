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

@interface HomePage : Page
@property CLLocationManager *location;
@property UIViewController *loose;
@end
@implementation HomePage
- (NSArray *)rows {
    return @[
        @[ @"About", ^(Page *p) { [p push:@"AboutPage"]; } ],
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
    UISwitch *s = [[UISwitch alloc] initWithFrame:CGRectMake(20, 640, 60, 30)];
    s.accessibilityLabel = @"Sync";
    [s addAction:[UIAction actionWithHandler:^(UIAction *a) { note(@"SWITCHED"); }] forControlEvents:UIControlEventValueChanged];
    [self.view addSubview:s];
    UIButton *off = [UIButton buttonWithType:UIButtonTypeSystem];
    off.frame = CGRectMake(120, 640, 120, 30);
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
