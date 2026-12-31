// Some apps ship pictures many times the size of a phone's screen and show them
// in a list. Each is decoded in full the first time it is drawn, which took
// 100 ms for one of 3072 by 3072. Fast mode gives the app a copy no larger than
// the screen, and keeps it on the Mac for the next run.
#import "Explore.h"
#import <CommonCrypto/CommonDigest.h>
#import <objc/runtime.h>

static const CGFloat kFarTooLarge = 1.5; // times the width of the screen

static NSString *gFolder, *gVersion;
static CGFloat gMost;                   // pixels, the longer side of a copy

static NSData *pixels(CGImageRef from, size_t w, size_t h, CGColorSpaceRef rgb, CGBitmapInfo layout) {
    NSMutableData *d = [NSMutableData dataWithLength:w * h * 4];
    CGContextRef c = CGBitmapContextCreate(d.mutableBytes, w, h, 8, w * 4, rgb, layout);
    if (!c) return nil;
    CGContextSetInterpolationQuality(c, kCGInterpolationHigh);
    CGContextDrawImage(c, CGRectMake(0, 0, w, h), from);
    CGContextRelease(c);
    return d;
}

// copyOf is one picture from the catalog at pw by ph pixels, made once per Mac.
static UIImage *copyOf(CGImageRef full, CGFloat scale, size_t pw, size_t ph, NSString *key) {
    CGColorSpaceRef rgb = CGColorSpaceCreateWithName(kCGColorSpaceSRGB);
    CGBitmapInfo layout = (CGBitmapInfo)kCGImageAlphaPremultipliedFirst | kCGBitmapByteOrder32Little; // what the display uses
    NSString *path = [gFolder stringByAppendingPathComponent:key];
    NSData *d = [NSData dataWithContentsOfFile:path options:NSDataReadingMappedAlways error:nil];
    if (d.length != pw * ph * 4) {
        d = pixels(full, pw, ph, rgb, layout);
        [d writeToFile:path atomically:YES];
    }
    CGDataProviderRef from = d ? CGDataProviderCreateWithCFData((__bridge CFDataRef)d) : NULL;
    CGImageRef g = from ? CGImageCreate(pw, ph, 8, 32, pw * 4, rgb, layout, from, NULL, true, kCGRenderingIntentDefault) : NULL;
    UIImage *small = g ? [UIImage imageWithCGImage:g scale:scale orientation:UIImageOrientationUp] : nil;
    CGImageRelease(g), CGDataProviderRelease(from), CGColorSpaceRelease(rgb);
    return small;
}

// A file outside the catalog can change while the catalog stays the same.
static BOOL isFile(NSString *name) {
    if (name.pathExtension.length) return YES;
    for (NSString *end in @[ @"", @"@2x", @"@3x", @"~iphone", @"@2x~iphone", @"@3x~iphone" ])
        if ([NSBundle.mainBundle pathForResource:[name stringByAppendingString:end] ofType:@"png"]) return YES;
    return NO;
}

// copies has the light and the dark picture when they differ, so a view still
// changes with the appearance. nil: leave this picture alone.
static UIImageAsset *copies(UIImage *i, NSString *name) {
    if (isFile(name) || i.imageOrientation != UIImageOrientationUp || !i.imageAsset) return nil;
    CGFloat w = i.size.width * i.scale, h = i.size.height * i.scale, k = gMost / MAX(w, h);
    size_t pw = MAX(1, round(w * k)), ph = MAX(1, round(h * k));
    UIImageAsset *all = [UIImageAsset new];
    CGImageRef last = NULL;
    UIImage *small = nil;
    for (NSNumber *style in @[ @(UIUserInterfaceStyleLight), @(UIUserInterfaceStyleDark) ]) {
        CGImageRef full[2];
        for (int contrast = 0; contrast < 2; contrast++) {
            UITraitCollection *t = [UITraitCollection.currentTraitCollection traitCollectionByModifyingTraits:^(id<UIMutableTraits> m) {
                m.userInterfaceStyle = style.integerValue;
                m.accessibilityContrast = contrast ? UIAccessibilityContrastHigh : UIAccessibilityContrastNormal;
            }];
            UIImage *one = [i.imageAsset imageWithTraitCollection:t];
            if (!CGSizeEqualToSize(one.size, i.size) || one.scale != i.scale) return nil;
            full[contrast] = one.CGImage;
        }
        if (!full[0] || full[0] != full[1]) return nil;
        if (full[0] != last) {
            NSString *key = [NSString stringWithFormat:@"%@-%zux%zu-%@-%@-%@", gVersion, pw, ph, NSBundle.mainBundle.preferredLocalizations.firstObject, style,
                                                       [name stringByAddingPercentEncodingWithAllowedCharacters:NSCharacterSet.alphanumericCharacterSet]];
            small = copyOf(full[0], i.scale * k, pw, ph, key);
        }
        if (!small) return nil;
        last = full[0];
        [all registerImage:small withTraitCollection:[UITraitCollection traitCollectionWithUserInterfaceStyle:style.integerValue]];
    }
    return all;
}

static UIImage *smaller(UIImage *i, NSString *name) {
    CGFloat longer = MAX(i.size.width, i.size.height) * i.scale;
    if (longer <= gMost * kFarTooLarge || !i.CGImage || i.images || i.isSymbolImage || i.renderingMode == UIImageRenderingModeAlwaysTemplate) return i;
    if (!UIEdgeInsetsEqualToEdgeInsets(i.capInsets, UIEdgeInsetsZero) || !UIEdgeInsetsEqualToEdgeInsets(i.alignmentRectInsets, UIEdgeInsetsZero)) return i;
    static NSMutableDictionary *made; // a UIImageAsset, or null for a picture to leave alone
    @synchronized(gFolder) {
        if (!made) made = [NSMutableDictionary dictionary];
        if (!made[name]) made[name] = copies(i, name) ?: NSNull.null;
        if (made[name] == NSNull.null) return i;
        return [made[name] imageWithTraitCollection:UITraitCollection.currentTraitCollection] ?: i;
    }
}

void smallerPictures(NSString *folder) {
    NSFileManager *fm = NSFileManager.defaultManager;
    NSBundle *app = NSBundle.mainBundle;
    NSData *assets = [NSData dataWithContentsOfFile:[app pathForResource:@"Assets" ofType:@"car"] ?: @"" options:NSDataReadingMappedAlways error:nil];
    if (!folder.length || !assets.length) return;
    gFolder = [folder stringByAppendingPathComponent:app.bundleIdentifier];
    // Its dates differ between simulators that have the same build.
    unsigned char sum[CC_SHA256_DIGEST_LENGTH];
    CC_SHA256(assets.bytes, (CC_LONG)assets.length, sum);
    gVersion = [NSString stringWithFormat:@"%016llx", *(uint64_t *)sum];
    gMost = UIScreen.mainScreen.nativeBounds.size.width;
    if (![fm createDirectoryAtPath:gFolder withIntermediateDirectories:YES attributes:nil error:nil]) return;
    // Copies from a build that hasn't run for a week are no use to anyone.
    for (NSString *f in [fm contentsOfDirectoryAtPath:gFolder error:nil]) {
        NSString *path = [gFolder stringByAppendingPathComponent:f];
        if (![f hasPrefix:gVersion] && [fm attributesOfItemAtPath:path error:nil].fileModificationDate.timeIntervalSinceNow < -7 * 86400)
            [fm removeItemAtPath:path error:nil];
    }
    SEL named = @selector(imageNamed:);
    Method m = class_getClassMethod(UIImage.class, named);
    UIImage *(*old)(id, SEL, NSString *) = (void *)method_getImplementation(m);
    method_setImplementation(m, imp_implementationWithBlock(^UIImage *(id me, NSString *name) {
        UIImage *i = old(me, named, name);
        return i && name ? smaller(i, name) : i;
    }));
}
