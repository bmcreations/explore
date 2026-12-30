// Fast mode's answer to "does this type conform to this protocol?". On a device
// Swift reads that from a table built ahead of time. A simulator has no such
// table, so the first time each pair of a type and a protocol is asked about,
// Swift reads every conformance of every loaded library: 337,000 of them in one
// app, about a millisecond each time, 1,800 times in a run.
//
// Most of those answers are no. The conformances are indexed here once, and a
// question the index can rule out is answered at once. Everything else, and
// every case that needs more than comparing addresses, still goes to Swift.
#import "Explore.h"
#import <dlfcn.h>
#import <mach-o/dyld.h>
#import <mach-o/getsect.h>
#import <mach/mach.h>
#import <objc/runtime.h>
#import <os/lock.h>

// ------------------------------------------------------------ the index

// One entry per conformance: a protocol, and the type's descriptor, class or
// hashed class name.
typedef struct { uintptr_t protocol, type; } Pair;
static Pair *gPairs;
static size_t gRoom, gCount;            // room is a power of two
static os_unfair_lock gLock = OS_UNFAIR_LOCK_INIT;

static Pair *slot(Pair *pairs, size_t room, Pair p) {
    size_t i = (p.protocol * 0x9E3779B97F4A7C15 ^ p.type * 0xC2B2AE3D27D4EB4F) >> 20;
    for (;; i++) {
        Pair *s = &pairs[i & (room - 1)];
        if (!s->protocol || (s->protocol == p.protocol && s->type == p.type)) return s;
    }
}

static BOOL has(const void *protocol, uintptr_t type) {
    os_unfair_lock_lock(&gLock);
    BOOL yes = slot(gPairs, gRoom, (Pair){ (uintptr_t)protocol, type })->protocol != 0;
    os_unfair_lock_unlock(&gLock);
    return yes;
}

static void add(const Pair *more, size_t n) {
    os_unfair_lock_lock(&gLock);
    if ((gCount + n) * 3 / 2 >= gRoom) {
        size_t room = gRoom ?: 1 << 19;
        while ((gCount + n) * 3 / 2 >= room) room *= 2;
        Pair *bigger = calloc(room, sizeof(Pair));
        for (size_t i = 0; i < gRoom; i++)
            if (gPairs[i].protocol) *slot(bigger, room, gPairs[i]) = gPairs[i];
        free(gPairs);
        gPairs = bigger;
        gRoom = room;
    }
    for (size_t i = 0; i < n; i++) {
        Pair *s = slot(gPairs, gRoom, more[i]);
        if (!s->protocol) *s = more[i], gCount++;
    }
    os_unfair_lock_unlock(&gLock);
}

static uintptr_t hashed(const char *name) {
    uintptr_t h = 0xCBF29CE484222325;
    while (*name) h = (h ^ (uint8_t)*name++) * 0x100000001B3;
    return h | 1; // never equal to an address
}

// Swift's records point to things by their distance from the field itself.
static const char *follow(const int32_t *field) { return (const char *)field + *field; }

static void addImage(const struct mach_header *header, intptr_t slide) {
    unsigned long size = 0;
    const int32_t *records = (const int32_t *)getsectiondata((const struct mach_header_64 *)header, "__TEXT", "__swift5_proto", &size);
    size_t count = records ? size / sizeof(int32_t) : 0, n = 0;
    if (!count) return;
    Pair *found = malloc(count * sizeof(Pair));
    for (size_t i = 0; i < count; i++) {
        const int32_t *d = (const int32_t *)follow(records + i); // protocol, type, witness table, flags
        if (!d[0]) continue;
        const char *protocol = d[0] & 1 ? *(const char **)(follow(d) - 1) : follow(d);
        const char *type = follow(d + 1);
        int kind = d[3] >> 3 & 7;
        if (kind == 1 || kind == 3) type = *(const char **)type; // a type or a class in another image
        if (protocol && type) found[n++] = (Pair){ (uintptr_t)protocol, kind == 2 ? hashed(type) : (uintptr_t)type };
    }
    add(found, n);
    free(found);
}

// ------------------------------------------------------------ the question

// A descriptor that isn't unique, such as an imported C struct's, has copies in
// other images and is compared by name.
static BOOL ruledOut(const int32_t *descriptor, const void *protocol) {
    return (*descriptor & 0x40) && !has(protocol, (uintptr_t)descriptor);
}

// surelyNot is NO when the type may conform or Swift has to work it out.
static BOOL surelyNot(const void *type, const void *protocol) {
    const uintptr_t *t = type;
    uintptr_t kind = t[0];
    switch (kind) {
    case 0x200: case 0x201: case 0x202: // struct, enum, optional
        return ruledOut((const int32_t *)t[1], protocol);
    case 0x302: case 0x304: case 0x306: // function, metatype, existential metatype
        return YES;
    case 0x303: { // existential: only one that is a single Swift protocol can conform
        uint32_t flags = ((const uint32_t *)type)[2], protocols = ((const uint32_t *)type)[3];
        if (protocols != 1 || !(flags & 0x80000000) || (t[2] & 1)) return YES;
        return ruledOut((const int32_t *)t[2], protocol);
    }
    }
    if (kind != 0x305 && kind != 0 && kind < 0x800) return NO;
    for (const uintptr_t *c = kind == 0x305 ? (const uintptr_t *)t[1] : t; c; ) { // a class, then its superclasses
        const uintptr_t *super = (const uintptr_t *)c[1];
        if (c[4] & 3) { // a Swift class
            const int32_t *descriptor = (const int32_t *)c[8];
            if (descriptor) {
                if (!ruledOut(descriptor, protocol)) return NO;
                // Its superclass may not be filled in yet.
                if (descriptor[5] && (!super || !super[1])) {
                    if (!super || strcmp(class_getName((__bridge Class)(void *)super), "NSObject")) return NO;
                }
            }
        } else if (has(protocol, (uintptr_t)c) || has(protocol, hashed(class_getName((__bridge Class)(void *)c)))) return NO;
        c = super;
    }
    return YES;
}

// ------------------------------------------------------------ asking it first

static const void *conforms(const void *type, const void *protocol, const void *(*swift)(const void *, const void *)) {
    return surelyNot(type, protocol) ? NULL : swift(type, protocol);
}
static const void *conformsIn(const void *type, const void *protocol, void *context, const void *(*swift)(const void *, const void *, void *)) {
    return surelyNot(type, protocol) ? NULL : swift(type, protocol, context);
}

// Each of these functions starts by loading a pointer to a replacement for
// itself, which Swift keeps for its own bug fixes: 0 before the first call, 1
// when there is none. overrideOf finds where it is loaded from.
static const void **overrideOf(const uint32_t *code) {
    for (int i = 0; i < 24; i++) {
        uint32_t page = code[i], load = code[i + 1], compare = code[i + 2];
        if ((page & 0x9F000000) != 0x90000000 || (load & 0xFFC00000) != 0xF9400000) continue; // adrp, ldr
        uint32_t from = load >> 5 & 31, to = load & 31;
        if ((page & 31) != from || compare != (0xF100041F | to << 5)) continue; // cmp to, #1
        BOOL jumps = NO;
        for (int j = i + 3; j < 96; j++) jumps |= code[j] == (0xD61F0000 | to << 5); // br to
        if (!jumps) return NULL;
        int64_t pages = (int32_t)((page >> 5 & 0x7FFFF) << 13) >> 11 | (page >> 29 & 3);
        return (const void **)(((uintptr_t)(code + i) & ~0xFFFul) + pages * 4096 + (load >> 10 & 0xFFF) * 8);
    }
    return NULL;
}

// Whether writing to the slot really changes what f does.
static BOOL gProbed;
static const void *probe(const void *type, const void *protocol) { return gProbed = YES, NULL; }
static BOOL controls(const void **slot, const void *(*f)(const void *, const void *, void *), const void *type, const void *protocol) {
    gProbed = NO;
    *slot = probe;
    const void *answer = f(type, protocol, NULL);
    *slot = (void *)1;
    return gProbed && !answer;
}

void indexConformances(void) {
#if TARGET_OS_SIMULATOR && defined(__arm64__)
    const void *(*ask)(const void *, const void *) = dlsym(RTLD_DEFAULT, "swift_conformsToProtocol");
    const void *type = dlsym(RTLD_DEFAULT, "$sSiN"), *protocol = dlsym(RTLD_DEFAULT, "$sSQMp"); // Int, Equatable
    if (!ask || !type || !protocol) return; // no Swift here
    struct { const char *name; const void *ours; } swaps[] = {
        { "swift_conformsToProtocol", conforms }, { "swift_conformsToProtocol2", conforms },
        { "swift_conformsToProtocolCommon", conforms }, { "swift_conformsToProtocolWithExecutionContext", conformsIn },
    };
    const void **found[4] = {0};
    for (int i = 0; i < 4; i++) {
        const void *(*f)(const void *, const void *, void *) = dlsym(RTLD_DEFAULT, swaps[i].name);
        if (!f || !f(type, protocol, NULL)) continue; // the call also has Swift look for a replacement
        const void **o = overrideOf((const uint32_t *)f);
        Dl_info here, there;
        if (!o || !dladdr(f, &here) || !dladdr(o, &there) || here.dli_fbase != there.dli_fbase) continue;
        if (*o == (void *)1 && controls(o, f, type, protocol)) found[i] = o;
    }
    _dyld_register_func_for_add_image(addImage); // runs for the images already here first
    if (!gPairs) return;
    for (int i = 0; i < 4; i++)
        if (found[i]) *found[i] = swaps[i].ours;
#endif
}
