// The connection to the Go program: an HTTP request that upgrades to one JSON
// value per line in both directions. It uses a plain socket because the app's
// own URL loading may be stubbed, logged or counted.
#import "Explore.h"
#import <netdb.h>
#import <netinet/in.h>
#import <netinet/tcp.h>
#import <sys/socket.h>

static int gSocket = -1;
static dispatch_queue_t gOut;

static BOOL writeAll(int fd, NSData *d) {
    const char *p = d.bytes;
    size_t left = d.length;
    while (left) {
        ssize_t n = write(fd, p, left);
        if (n <= 0) return NO;
        p += n, left -= n;
    }
    return YES;
}

static int dial(NSString *server) {
    NSRange colon = [server rangeOfString:@":" options:NSBackwardsSearch];
    if (colon.location == NSNotFound) return -1;
    NSString *host = [[server substringToIndex:colon.location] stringByTrimmingCharactersInSet:[NSCharacterSet characterSetWithCharactersInString:@"[]"]];
    struct addrinfo want = {.ai_socktype = SOCK_STREAM}, *list = NULL;
    if (getaddrinfo(host.UTF8String, [server substringFromIndex:colon.location + 1].UTF8String, &want, &list)) return -1;
    int fd = -1;
    for (struct addrinfo *a = list; a && fd < 0; a = a->ai_next) {
        fd = socket(a->ai_family, a->ai_socktype, a->ai_protocol);
        if (fd >= 0 && connect(fd, a->ai_addr, a->ai_addrlen)) close(fd), fd = -1;
    }
    freeaddrinfo(list);
    int one = 1;
    if (fd >= 0) {
        setsockopt(fd, IPPROTO_TCP, TCP_NODELAY, &one, sizeof one);
        setsockopt(fd, SOL_SOCKET, SO_NOSIGPIPE, &one, sizeof one);
    }
    return fd;
}

static void readLines(int fd, void (^onLine)(NSDictionary *)) {
    NSMutableData *buf = [NSMutableData data];
    NSData *headEnd = [@"\r\n\r\n" dataUsingEncoding:NSUTF8StringEncoding], *nl = [@"\n" dataUsingEncoding:NSUTF8StringEncoding];
    BOOL open = NO;
    char chunk[4096];
    ssize_t n;
    while ((n = read(fd, chunk, sizeof chunk)) > 0) {
        [buf appendBytes:chunk length:n];
        if (!open) {
            NSRange r = [buf rangeOfData:headEnd options:0 range:NSMakeRange(0, buf.length)];
            if (r.location == NSNotFound) continue;
            if (buf.length < 12 || memcmp(buf.bytes, "HTTP/1.1 101", 12)) return;
            [buf replaceBytesInRange:NSMakeRange(0, NSMaxRange(r)) withBytes:NULL length:0];
            open = YES;
        }
        NSRange r;
        while ((r = [buf rangeOfData:nl options:0 range:NSMakeRange(0, buf.length)]).location != NSNotFound) {
            id msg = [NSJSONSerialization JSONObjectWithData:[buf subdataWithRange:NSMakeRange(0, r.location)] options:0 error:nil];
            [buf replaceBytesInRange:NSMakeRange(0, NSMaxRange(r)) withBytes:NULL length:0];
            if ([msg isKindOfClass:NSDictionary.class]) onMain(^{ onLine(msg); });
        }
    }
}

void wireOpen(NSString *server, NSString *token, void (^onLine)(NSDictionary *)) {
    gOut = dispatch_queue_create("explore.out", dispatch_queue_attr_make_with_qos_class(DISPATCH_QUEUE_SERIAL, QOS_CLASS_USER_INTERACTIVE, 0));
    dispatch_suspend(gOut); // until connected
    NSThread *t = [[NSThread alloc] initWithBlock:^{
        gSocket = dial(server);
        if (gSocket >= 0) {
            NSString *hello = [NSString stringWithFormat:@"GET /agent HTTP/1.1\r\nHost: %@\r\nConnection: Upgrade\r\nUpgrade: explore\r\nX-Explore-Token: %@\r\n\r\n", server, token];
            writeAll(gSocket, [hello dataUsingEncoding:NSUTF8StringEncoding]);
        }
        dispatch_resume(gOut);
        if (gSocket >= 0) readLines(gSocket, onLine);
        onMain(^{ onLine(nil); });
    }];
    t.name = @"explore";
    t.qualityOfService = NSQualityOfServiceUserInteractive;
    [t start];
}

void wireSend(NSDictionary *d) {
    dispatch_async(gOut, ^{
        NSMutableData *b = [[NSJSONSerialization dataWithJSONObject:d options:0 error:nil] mutableCopy];
        if (!b) b = [[@"{\"problems\":[\"text on this screen is not valid Unicode\"]}" dataUsingEncoding:NSUTF8StringEncoding] mutableCopy];
        [b appendBytes:"\n" length:1];
        if (gSocket >= 0 && !writeAll(gSocket, b)) shutdown(gSocket, SHUT_RDWR);
    });
}
