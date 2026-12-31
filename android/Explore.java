package explore;

import android.app.Activity;
import android.content.Intent;
import android.os.Handler;
import android.os.Looper;
import android.os.SystemClock;
import android.util.Log;
import android.view.Choreographer;
import org.json.JSONArray;
import org.json.JSONException;
import org.json.JSONObject;

/**
 * The loop: wait for the app to be still, report what it shows, do what the answer says. It looks
 * between two frames on the main thread, so nothing the app has queued is ever overtaken.
 */
public final class Explore {
    private static final int QUIET = 30;        // ms unchanged, over two looks
    private static final int LOOK_SHARE = 4;    // the app gets this many times what the last look took
    private static final int STARTING = 150;    // how long an activity may take to begin to open
    private static final int GIVE_UP = 1500;    // report a screen that never holds still
    private static final int FIRST = 20000;     // longer for the first screen to appear
    private static final int AWAY = 1000;       // something else covers the app
    private static final int ASKED = 200;       // the same, when the app asked for a permission

    private final Handler main = new Handler(Looper.getMainLooper());
    private Wire wire;
    private Screen shown;                       // the last one reported
    private boolean waiting, done, first = true;
    private String result = "ok";
    private long acted, changed, looked, took, away, patience, last;
    private int stable;

    /** Called by the agent, with loupe's "key=value,..." list. */
    public static void start(String options) {
        String server = "", token = "";
        int warmup = 0;
        for (String o : options.split(",")) {
            int eq = o.indexOf('=');
            if (eq < 0) continue;
            String v = o.substring(eq + 1);
            switch (o.substring(0, eq)) {
                case "server": server = v.substring(v.indexOf(':') + 1); break;
                case "token": token = v; break;
                case "warmup": warmup = Integer.parseInt(v); break;
                default:
            }
        }
        String to = server, as = token;
        Explore x = new Explore();
        x.main.postDelayed(() -> x.begin(to, as), warmup);
    }

    static void log(String what, Throwable e) {
        Log.w("Explore", what + ": " + e);
    }

    private void begin(String server, String token) {
        wire = new Wire(server, token, m -> main.post(() -> {
            if (m == null) finish();
            else act(m);
        }));
        try {
            Gate.install(Hidden.of("android.app.ActivityThread", "currentActivityThread"));
        } catch (ReflectiveOperationException e) {
            broken(e);
            return;
        }
        startWaiting();
    }

    /** A private name this Android doesn't have. Pressing on would do something else than promised. */
    private void broken(Throwable e) {
        log("this Android", e);
        try {
            wire.send(new JSONObject().put("problems", new JSONArray().put(e.toString())));
        } catch (JSONException never) {
            throw new IllegalStateException(never);
        }
        finish();
    }

    private void finish() {
        done = true;
        Gate.open = true;
    }

    private void startWaiting() {
        acted = changed = SystemClock.uptimeMillis();
        last = stable = 0;
        away = 0;
        if (waiting) return;
        waiting = true;
        next();
    }

    /** Looks again when the frame that comes next has been laid out. */
    private void next() {
        Choreographer.getInstance().postFrameCallback(t -> main.post(this::look));
    }

    private void look() {
        if (done || !waiting) return;
        long now = SystemClock.uptimeMillis();
        if (now - looked < took * LOOK_SHARE) {
            next();
            return;
        }
        try {
            Screen s = Screen.read();
            looked = SystemClock.uptimeMillis();
            took = looked - now;
            if (s.activity == null) {
                if (away == 0) away = now;
                if (now - away > Math.max(patience, Gate.asked ? ASKED : AWAY)) report(s, false);
                else next();
                return;
            }
            if (away != 0) startWaiting(); // it came back: settle from here
            boolean moving = s.moving || now - Gate.started < STARTING || !Looper.myQueue().isIdle();
            if (moving || s.sig != last) {
                last = moving ? 0 : s.sig;
                changed = now;
                stable = 0;
            } else {
                stable++;
            }
            boolean late = now - acted > (first ? FIRST : GIVE_UP);
            // Nothing to press means the next screen hasn't drawn yet.
            if (late || stable > 0 && now - changed >= QUIET && s.clickable) report(s, late);
            else next();
        } catch (ReflectiveOperationException e) {
            broken(e);
        }
    }

    private void report(Screen s, boolean late) throws ReflectiveOperationException {
        waiting = first = Gate.asked = false;
        patience = 0;
        shown = s;
        try {
            JSONObject o = new JSONObject().put("active", s.activity != null).put("result", result).put("timeout", late)
                    .put("settleMs", SystemClock.uptimeMillis() - acted);
            if (s.activity != null) o.put("screen", s.json());
            wire.send(o);
        } catch (JSONException e) {
            throw new IllegalStateException(e);
        }
        result = "ok";
    }

    private void act(JSONObject m) {
        String op = m.optString("op");
        if (op.equals("stop")) finish();
        if (done || waiting) return; // out of turn
        try {
            switch (op) {
                case "press":
                    if (press(m)) return;
                    break;
                case "reset":
                    if (shown.activity != null) again(shown.activity);
                    break;
                case "observe":
                    patience = m.optLong("ms");
                    if (m.has("on") && shown.activity != null && shown.window != shown.activity.getWindow().getDecorView()) {
                        shown.back();
                        result = "uncovered";
                    }
                    break;
                default:
                    return;
            }
        } catch (ReflectiveOperationException e) {
            broken(e);
            return;
        }
        startWaiting();
    }

    /** Presses what was reported, if it is still that. True when waiting starts by itself. */
    private boolean press(JSONObject m) throws ReflectiveOperationException {
        int i = m.optInt("index");
        Screen now = Screen.read();
        if (now.activity == null || now.activity != shown.activity || now.window != shown.window) {
            result = "gone";
            return false;
        }
        if (m.optString("kind").equals("back")) {
            now.back();
            return false;
        }
        Screen.Node n = i < shown.all.size() ? shown.all.get(i) : null;
        if (now.sig == shown.sig) n = n == null ? null : now.all.get(i);
        else n = n == null || m.optBoolean("numbers") ? null : now.still(n);
        if (n == null) {
            result = "gone";
            return false;
        }
        if (m.optString("kind").equals("scroll")) {
            Screen.scroll(n);
            return false;
        }
        now.press(n, this::startWaiting);
        return true;
    }

    /** Opens the app anew on its first screen, without ending its process. */
    private static void again(Activity a) {
        Intent i = a.getPackageManager().getLaunchIntentForPackage(a.getPackageName());
        if (i != null) a.startActivity(i.addFlags(Intent.FLAG_ACTIVITY_NEW_TASK | Intent.FLAG_ACTIVITY_CLEAR_TASK));
    }

    private Explore() {}
}
