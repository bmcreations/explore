//go:build darwin && cgo

package main

// #include <os/lock.h>
// #include <pthread.h>
//
// enum { kMost = 256 };
// static os_unfair_lock gLock = OS_UNFAIR_LOCK_INIT;
// static struct { pthread_t thread; int policy; struct sched_param was; } gRaised[kMost];
// static int gCount, gWalks;
//
// static void walkBegins(void) {
//     os_unfair_lock_lock(&gLock);
//     gWalks++;
//     os_unfair_lock_unlock(&gLock);
// }
//
// static void walkEnds(void) {
//     os_unfair_lock_lock(&gLock);
//     if (--gWalks == 0) {
//         for (int i = 0; i < gCount; i++) pthread_setschedparam(gRaised[i].thread, gRaised[i].policy, &gRaised[i].was);
//         gCount = 0;
//     }
//     os_unfair_lock_unlock(&gLock);
// }
//
// static void hurry(void) {
//     pthread_t me = pthread_self();
//     os_unfair_lock_lock(&gLock);
//     int i = 0;
//     while (i < gCount && gRaised[i].thread != me) i++;
//     if (gWalks && i == gCount && i < kMost && !pthread_getschedparam(me, &gRaised[i].policy, &gRaised[i].was)) {
//         struct sched_param p = {.sched_priority = 47};
//         if (!pthread_setschedparam(me, SCHED_OTHER, &p)) gRaised[gCount++].thread = me;
//     }
//     os_unfair_lock_unlock(&gLock);
// }
import "C"

// hurry gives the thread it is called on the priority of an app's main thread
// until no walk is left. Go's threads start at the default, 31, below
// everything the apps run in the foreground. With few cores free, an app that
// waits for an answer then waits for the other apps too.
//
// A goroutine moves between threads, and the thread that waits for the network
// is a different one each time, so the walk calls this for every observation
// and soon all the threads it uses are raised. Keeping each goroutine on one
// raised thread is slower: the thread that wakes it up isn't raised. No
// goroutine here ends while locked to its thread, so the threads live on and
// walkEnds can lower them.
func hurry() { C.hurry() }

func walkBegins() { C.walkBegins() }
func walkEnds()   { C.walkEnds() }
