// The way in: loupe has Android attach this to the running app, and it starts
// the Java half from its dex. It runs called by the system itself, so it may do
// what an app may not: open the private API the Java half reads the screen with.
#include <android/log.h>
#include <jni.h>
#include <string.h>

static int failed(JNIEnv *env, const char *what) {
    if (!(*env)->ExceptionCheck(env)) return 0;
    __android_log_print(ANDROID_LOG_ERROR, "Explore", "%s failed", what);
    (*env)->ExceptionDescribe(env);
    (*env)->ExceptionClear(env);
    return 1;
}

// options is loupe's list, "runtime=<dex>,server=<socket>,token=...".
JNIEXPORT jint JNICALL Agent_OnAttach(JavaVM *vm, char *options, void *reserved) {
    JNIEnv *env;
    if ((*vm)->GetEnv(vm, (void **)&env, JNI_VERSION_1_6) != JNI_OK) return JNI_ERR;
    char dex[512] = "";
    const char *at = options ? strstr(options, "runtime=") : NULL;
    size_t n = at ? strcspn(at + 8, ",") : 0;
    if (!n || n >= sizeof dex) return JNI_ERR;
    memcpy(dex, at + 8, n);

    jclass strings = (*env)->FindClass(env, "java/lang/String");
    jobjectArray all = (*env)->NewObjectArray(env, 1, strings, (*env)->NewStringUTF(env, "L"));
    jclass runtime = (*env)->FindClass(env, "dalvik/system/VMRuntime");
    if (failed(env, "VMRuntime")) return JNI_ERR;
    jmethodID get = (*env)->GetStaticMethodID(env, runtime, "getRuntime", "()Ldalvik/system/VMRuntime;");
    if (failed(env, "getRuntime")) return JNI_ERR;
    jmethodID open = (*env)->GetMethodID(env, runtime, "setHiddenApiExemptions", "([Ljava/lang/String;)V");
    if (failed(env, "setHiddenApiExemptions")) return JNI_ERR;
    (*env)->CallVoidMethod(env, (*env)->CallStaticObjectMethod(env, runtime, get), open, all);
    if (failed(env, "opening the private API")) return JNI_ERR;

    jclass loaders = (*env)->FindClass(env, "java/lang/ClassLoader");
    jobject parent = (*env)->CallStaticObjectMethod(env, loaders,
        (*env)->GetStaticMethodID(env, loaders, "getSystemClassLoader", "()Ljava/lang/ClassLoader;"));
    jclass dexes = (*env)->FindClass(env, "dalvik/system/DexClassLoader");
    jmethodID make = (*env)->GetMethodID(env, dexes, "<init>",
        "(Ljava/lang/String;Ljava/lang/String;Ljava/lang/String;Ljava/lang/ClassLoader;)V");
    jobject loader = (*env)->NewObject(env, dexes, make, (*env)->NewStringUTF(env, dex), NULL, NULL, parent);
    if (failed(env, "opening the dex")) return JNI_ERR;
    jclass explore = (*env)->CallObjectMethod(env, loader,
        (*env)->GetMethodID(env, loaders, "loadClass", "(Ljava/lang/String;)Ljava/lang/Class;"),
        (*env)->NewStringUTF(env, "explore.Explore"));
    if (failed(env, "loading Explore")) return JNI_ERR;
    jmethodID start = (*env)->GetStaticMethodID(env, explore, "start", "(Ljava/lang/String;)V");
    if (failed(env, "finding start")) return JNI_ERR;
    (*env)->CallStaticVoidMethod(env, explore, start, (*env)->NewStringUTF(env, options));
    return failed(env, "start") ? JNI_ERR : JNI_OK;
}
