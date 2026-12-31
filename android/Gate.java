package explore;

import android.app.Activity;
import android.app.Instrumentation;
import android.content.ComponentName;
import android.content.Context;
import android.content.Intent;
import android.os.Bundle;
import android.os.IBinder;
import android.os.SystemClock;
import java.lang.reflect.Field;
import java.lang.reflect.InvocationTargetException;
import java.lang.reflect.Modifier;

/**
 * Stands where every activity the app starts goes through. One of another app is
 * answered as if the person had come straight back from it. The execStartActivity
 * methods replace private ones of the same name, so nothing marks them as overrides.
 */
public final class Gate extends Instrumentation {
    static boolean open;    // nobody is deciding any more: hold nothing back
    static boolean asked;   // the app asked for a permission, so Android is about to cover it
    static long started = -1000;

    private final Instrumentation real;

    private Gate(Instrumentation real) {
        this.real = real;
    }

    static void install(Object thread) throws ReflectiveOperationException {
        Instrumentation real = (Instrumentation) Hidden.get(thread, "mInstrumentation");
        Gate gate = new Gate(real);
        for (Field f : Instrumentation.class.getDeclaredFields()) {
            if (Modifier.isStatic(f.getModifiers())) continue;
            f.setAccessible(true);
            f.set(gate, f.get(real));
        }
        Hidden.set(thread, "mInstrumentation", gate);
        for (Activity a : Screen.activities()) Hidden.set(a, "mInstrumentation", gate);
    }

    /** Says whether the app may start this, and notes that the screen is about to change. */
    private static boolean lets(Context from, Intent i) {
        if (open) return true;
        if ("android.content.pm.action.REQUEST_PERMISSIONS".equals(i.getAction())) {
            asked = true;
        } else {
            ComponentName to = i.getComponent() != null ? i.getComponent() : i.resolveActivity(from.getPackageManager());
            if (to == null || !to.getPackageName().equals(from.getPackageName())) return false;
        }
        started = SystemClock.uptimeMillis();
        return true;
    }

    private static ActivityResult declined(int code) {
        return code >= 0 ? new ActivityResult(Activity.RESULT_CANCELED, null) : null;
    }

    public ActivityResult execStartActivity(Context who, IBinder context, IBinder token, Activity target, Intent i, int code, Bundle options) {
        if (!lets(who, i)) return declined(code);
        return (ActivityResult) pass("execStartActivity", new Class<?>[] {Context.class, IBinder.class, IBinder.class, Activity.class, Intent.class, int.class, Bundle.class},
                who, context, token, target, i, code, options);
    }

    public ActivityResult execStartActivity(Context who, IBinder context, IBinder token, String target, Intent i, int code, Bundle options) {
        if (!lets(who, i)) return declined(code);
        return (ActivityResult) pass("execStartActivity", new Class<?>[] {Context.class, IBinder.class, IBinder.class, String.class, Intent.class, int.class, Bundle.class},
                who, context, token, target, i, code, options);
    }

    public void execStartActivities(Context who, IBinder context, IBinder token, Activity target, Intent[] all, Bundle options) {
        for (Intent i : all) {
            if (!lets(who, i)) return;
        }
        pass("execStartActivities", new Class<?>[] {Context.class, IBinder.class, IBinder.class, Activity.class, Intent[].class, Bundle.class},
                who, context, token, target, all, options);
    }

    private Object pass(String name, Class<?>[] takes, Object... args) {
        try {
            return Instrumentation.class.getMethod(name, takes).invoke(real, args);
        } catch (InvocationTargetException e) {
            throw Gate.<RuntimeException>same(e.getCause()); // the app may catch ActivityNotFoundException
        } catch (ReflectiveOperationException e) {
            throw new IllegalStateException(e);
        }
    }

    @SuppressWarnings("unchecked")
    private static <T extends Throwable> RuntimeException same(Throwable t) throws T {
        throw (T) t;
    }
}
