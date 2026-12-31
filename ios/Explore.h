// explore's library: loaded into an app under test by DYLD_INSERT_LIBRARIES. It
// watches the app settle, reports what is on screen and presses what it is told
// to. Every decision is made by the Go program at the other end of Wire.m.
#import <UIKit/UIKit.h>

// A control a finger could press right now.
@interface Act : NSObject
@property(copy) NSString *name, *kind, *cls, *ident, *label, *spoken;
@property(copy) NSArray<NSString *> *ids, *classes; // every accessibility identifier and view class in it
@property BOOL destructive;            // an alert button iOS draws in red
@property BOOL cut;                    // spoken doesn't hold all of its text
@property(weak) UIView *view;          // nil for an accessibility element
@property(strong) id element;          // the accessibility element, or nil
@property(weak) UIView *host;          // the view that vends the element
@property(weak) UIWindow *window;
@property CGPoint point;               // where to touch, in the window
@property CGRect frame;
@end

@interface Snap : NSObject
@property uint64_t sig;                // hash of everything visible
@property BOOL moving, remote, sheet, alertCut;
@property BOOL unlaid;                 // a view on screen is waiting to be laid out
@property BOOL read;                   // the controls were read
@property(copy) NSString *controller, *alert;
@property(weak) UIViewController *top;
@property(strong) NSArray<NSString *> *visible;
@property(strong) NSMutableArray<Act *> *acts;
@end

double nowMs(void);
void onMain(void (^b)(void));

// Tree.m. Without controls, a tree that is still moving is not read.
Snap *snapshot(BOOL controls);
Snap *snapshotIfStill(uint64_t sig);    // with controls, but only on a screen that is still and has this sig
NSArray<UIWindow *> *appWindows(void);
Act *stillThere(Snap *shown, Act *a, BOOL numbers);
BOOL uncover(NSString *controller, UIViewController *top);
void watchKeyboard(void);
extern BOOL gFastReads;                 // don't ask again what a finger reaches on a screen seen before; screens of other processes are empty

// Touch.m
BOOL touchReady(NSMutableArray<NSString *> *missing);
void press(Act *a, void (^done)(void));
void goToRoot(void);

// Hooks.m
void hookBeforeLaunch(BOOL fast, BOOL headless); // before any of the app's code
void idleQueues(NSString *labels);      // fast mode's, before the app's code: these never run
void hookAfterWarmup(BOOL fast, NSMutableArray<NSString *> *missing);
void hooksStarted(void);               // fast mode's clock starts running ahead
BOOL animationsPending(void);
BOOL answersPending(void);
void wipeData(NSString *groups);

// Frames.m, for fast mode when the app is drawn
void framesReady(void);
void framesSettled(void);               // draw this screen, and nothing after it until the next call
void framesDone(void);                  // the app draws for itself again

// Pictures.m
void smallerPictures(NSString *folder); // fast mode's, when the app is drawn

// Conformances.m
void indexConformances(void);           // fast mode's, once and before the app's code

// Wire.m. Lines arrive on the main queue; nil means the connection closed.
void wireOpen(NSString *server, NSString *token, void (^onLine)(NSDictionary *));
void wireSend(NSDictionary *d);
