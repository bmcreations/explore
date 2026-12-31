package explore;

import android.app.Activity;
import android.graphics.Point;
import android.graphics.Rect;
import android.os.IBinder;
import android.os.SystemClock;
import android.view.InputDevice;
import android.view.InputEvent;
import android.view.KeyEvent;
import android.view.MotionEvent;
import android.view.View;
import android.view.ViewGroup;
import android.view.WindowManager;
import android.view.accessibility.AccessibilityNodeInfo;
import android.view.accessibility.AccessibilityNodeInfo.AccessibilityAction;
import android.view.accessibility.AccessibilityNodeProvider;
import android.webkit.WebView;
import java.util.ArrayList;
import java.util.Arrays;
import java.util.Collection;
import java.util.LinkedHashSet;
import java.util.List;
import java.util.Map;
import java.util.Objects;
import java.util.Set;
import org.json.JSONArray;
import org.json.JSONException;
import org.json.JSONObject;

/**
 * What the app shows right now: the accessibility tree of the window in front, as Android would
 * hand it to a screen reader, read without leaving the process. Compose has its tree in the same
 * place.
 */
final class Screen {
    /** One element. Its index is its place in the tree, parents before children. */
    static final class Node {
        final View view;
        final AccessibilityNodeProvider provider; // of what the view draws itself, such as Compose
        final int id;                             // which of those, or the view
        final Rect at = new Rect();
        final List<Node> inside = new ArrayList<>();
        int index;
        String cls, name, text, desc;
        boolean clickable, scrollable, more, less, checkable, checked, selected, focused, password, enabled;

        Node(View view, AccessibilityNodeProvider provider, int id, AccessibilityNodeInfo n) {
            this.view = view;
            this.provider = provider;
            this.id = id;
            n.getBoundsInScreen(at);
            cls = str(n.getClassName());
            cls = cls.substring(cls.lastIndexOf('.') + 1);
            name = str(n.getViewIdResourceName());
            text = str(n.getText());
            desc = str(n.getContentDescription());
            clickable = n.isClickable();
            scrollable = n.isScrollable();
            more = n.getActionList().contains(AccessibilityAction.ACTION_SCROLL_FORWARD);
            less = n.getActionList().contains(AccessibilityAction.ACTION_SCROLL_BACKWARD);
            checkable = n.isCheckable();
            checked = n.isChecked();
            selected = n.isSelected();
            focused = n.isFocused();
            password = n.isPassword();
            enabled = n.isEnabled();
        }

        private static String str(CharSequence s) {
            return s == null ? "" : s.toString();
        }

        /** Everything that tells it from another, but not where it is. */
        int print() {
            int h = Objects.hash(cls, name, text, desc, clickable, scrollable, more, less, checkable, checked, selected, focused, password, enabled);
            for (Node n : inside) h = h * 31 + n.print();
            return h;
        }

        JSONObject json() throws JSONException {
            JSONObject o = new JSONObject().put("class", cls).put("bounds", new JSONArray(Arrays.asList(at.left, at.top, at.right, at.bottom)));
            if (!name.isEmpty()) o.put("id", name);
            if (!text.isEmpty()) o.put("text", text);
            if (!desc.isEmpty()) o.put("desc", desc);
            if (clickable) o.put("clickable", true);
            if (scrollable) o.put("scrollable", true).put("scrollForward", more).put("scrollBackward", less);
            if (checkable) o.put("checkable", true);
            if (checked) o.put("checked", true);
            if (selected) o.put("selected", true);
            if (focused) o.put("focused", true);
            if (password) o.put("password", true);
            if (!enabled) o.put("disabled", true);
            if (!inside.isEmpty()) {
                JSONArray a = new JSONArray();
                for (Node n : inside) a.put(n.json());
                o.put("children", a);
            }
            return o;
        }
    }

    Activity activity;  // the one in front, or null when something else is
    View window;        // the one of its windows that takes touches
    long sig;
    boolean moving, clickable;
    final List<Node> all = new ArrayList<>();

    static Screen read() throws ReflectiveOperationException {
        Screen s = new Screen();
        Activity front = null;
        for (Activity a : activities()) {
            if (!a.isFinishing() && (Boolean) Hidden.call(a, "isResumed")) front = a;
        }
        if (front == null) return s;
        boolean focus = false;
        List<View> covers = new ArrayList<>();
        for (View w : windows(front)) { // the last one is on top
            focus |= w.hasWindowFocus();
            int flags = params(w).flags;
            if ((flags & WindowManager.LayoutParams.FLAG_NOT_FOCUSABLE) == 0) {
                s.window = w;
                covers.clear();
            } else if ((flags & WindowManager.LayoutParams.FLAG_NOT_TOUCHABLE) == 0) {
                covers.add(w); // a tooltip or the like
            }
        }
        if (s.window == null || !focus) return s;
        s.activity = front;
        s.add(s.window, null);
        long h = System.identityHashCode(front);
        for (Node n : s.all) {
            for (View w : covers) n.clickable &= !on(w).contains(n.at.centerX(), n.at.centerY());
            s.clickable |= n.clickable;
            h = h * 31 + n.at.hashCode();
        }
        if (!s.all.isEmpty()) h = h * 31 + s.all.get(0).print();
        s.sig = h;
        s.moving = s.window.isLayoutRequested();
        return s;
    }

    /** The windows of an activity that can be seen, the one on top last. */
    private static List<View> windows(Activity a) throws ReflectiveOperationException {
        Object global = Hidden.of("android.view.WindowManagerGlobal", "getInstance");
        List<?> all = new ArrayList<>((List<?>) Hidden.get(global, "mViews"));
        Collection<?> dying = (Collection<?>) Hidden.get(global, "mDyingViews");
        Set<Object> tokens = new LinkedHashSet<>(Arrays.asList(Hidden.call(a, "getActivityToken")));
        List<View> out = new ArrayList<>();
        for (Object o : all) {
            View w = (View) o;
            IBinder of = params(w) == null ? null : params(w).token; // a menu's is that of the window it belongs to
            if (dying.contains(w) || w.getWindowVisibility() != View.VISIBLE || !w.isShown() || !tokens.contains(of)) continue;
            tokens.add(w.getWindowToken());
            out.add(w);
        }
        return out;
    }

    private static WindowManager.LayoutParams params(View window) {
        return window.getLayoutParams() instanceof WindowManager.LayoutParams ? (WindowManager.LayoutParams) window.getLayoutParams() : null;
    }

    private static Rect on(View window) {
        int[] at = new int[2];
        window.getLocationOnScreen(at);
        return new Rect(at[0], at[1], at[0] + window.getWidth(), at[1] + window.getHeight());
    }

    private void add(View v, Node in) throws ReflectiveOperationException {
        if (v.getVisibility() != View.VISIBLE) return;
        AccessibilityNodeProvider p = v instanceof WebView ? null : v.getAccessibilityNodeProvider();
        if (p != null) {
            add(v, p, AccessibilityNodeProvider.HOST_VIEW_ID, in);
            return;
        }
        Node n = keep(new Node(v, null, 0, v.createAccessibilityNodeInfo()), v.isAttachedToWindow() && seen(v), in);
        if (n == null || !(v instanceof ViewGroup) || v instanceof WebView) return;
        ViewGroup g = (ViewGroup) v;
        List<View> kids = new ArrayList<>();
        for (int i = 0; i < g.getChildCount(); i++) kids.add(g.getChildAt(i));
        kids.sort((a, b) -> Float.compare(a.getZ(), b.getZ()));
        for (View k : kids) add(k, n);
    }

    private static boolean seen(View v) {
        return v.getAlpha() > 0 && v.getGlobalVisibleRect(new Rect());
    }

    /** What a view draws itself comes from its provider, down to the views among it. */
    private void add(View host, AccessibilityNodeProvider p, int id, Node in) throws ReflectiveOperationException {
        AccessibilityNodeInfo info = p.createAccessibilityNodeInfo(id);
        if (info == null) return;
        Node n = keep(new Node(host, p, id, info), info.isVisibleToUser(), in);
        if (n == null) return;
        for (int i = 0; i < info.getChildCount(); i++) {
            long kid = (Long) AccessibilityNodeInfo.class.getMethod("getChildId", int.class).invoke(info, i);
            int view = (int) kid, virtual = (int) (kid >> 32); // as makeNodeId packs them
            if (view == (Integer) Hidden.call(host, "getAccessibilityViewId")) {
                if (virtual != id) add(host, p, virtual, n);
                continue;
            }
            View other = find(host, view);
            if (other != null) add(other, n);
        }
    }

    private static View find(View in, int id) throws ReflectiveOperationException {
        if ((Integer) Hidden.call(in, "getAccessibilityViewId") == id) return in;
        if (!(in instanceof ViewGroup)) return null;
        ViewGroup g = (ViewGroup) in;
        for (int i = 0; i < g.getChildCount(); i++) {
            View v = find(g.getChildAt(i), id);
            if (v != null) return v;
        }
        return null;
    }

    private Node keep(Node n, boolean seen, Node in) {
        if (!seen) return null;
        n.index = all.size();
        all.add(n);
        if (in != null) in.inside.add(n);
        return n;
    }

    /** The same element here, if it reads as it did and a finger would still land on it. */
    Node still(Node was) {
        Node same = null, top = null;
        for (Node n : all) {
            if (n.view == was.view && n.id == was.id) same = n;
        }
        if (same == null || same.print() != was.print()) return null;
        if (!was.clickable) return same;
        for (Node n : all) {
            if ((n.clickable || n.cls.endsWith("EditText")) && n.at.contains(same.at.centerX(), same.at.centerY())) top = n;
        }
        return top == same ? same : null;
    }

    /** Sends a finger down and up again to the middle of it, the way the system would. */
    void press(Node n, Runnable done) throws ReflectiveOperationException {
        Rect w = on(window);
        float x = n.at.centerX() - w.left, y = n.at.centerY() - w.top;
        long down = SystemClock.uptimeMillis();
        input(touch(down, MotionEvent.ACTION_DOWN, x, y));
        window.postDelayed(() -> {
            try {
                input(touch(down, MotionEvent.ACTION_UP, x, y));
            } catch (ReflectiveOperationException e) {
                Explore.log("lifting the finger", e);
            }
            done.run();
        }, 10);
    }

    private static MotionEvent touch(long down, int action, float x, float y) {
        MotionEvent e = MotionEvent.obtain(down, SystemClock.uptimeMillis(), action, x, y, 0);
        e.setSource(InputDevice.SOURCE_TOUCHSCREEN);
        return e;
    }

    void back() throws ReflectiveOperationException {
        long now = SystemClock.uptimeMillis();
        input(new KeyEvent(now, now, KeyEvent.ACTION_DOWN, KeyEvent.KEYCODE_BACK, 0));
        input(new KeyEvent(now, now, KeyEvent.ACTION_UP, KeyEvent.KEYCODE_BACK, 0));
    }

    private void input(InputEvent e) throws ReflectiveOperationException {
        Object root = Hidden.call(window, "getViewRootImpl");
        root.getClass().getMethod("dispatchInputEvent", InputEvent.class).invoke(root, e);
    }

    static void scroll(Node n) {
        int down = AccessibilityAction.ACTION_SCROLL_FORWARD.getId();
        if (n.provider != null) n.provider.performAction(n.id, down, null);
        else n.view.performAccessibilityAction(down, null);
    }

    JSONObject json() throws JSONException, ReflectiveOperationException {
        Point size = new Point();
        activity.getWindowManager().getDefaultDisplay().getRealSize(size);
        JSONObject o = new JSONObject().put("width", size.x).put("height", size.y).put("activity", activity.getClass().getName());
        JSONArray names = new JSONArray(), nodes = new JSONArray();
        fragments(activity, "getSupportFragmentManager", names);
        if (!all.isEmpty()) nodes.put(all.get(0).json());
        return o.put("fragments", names).put("nodes", nodes);
    }

    /** The classes of the fragments on screen. The library that has them may not be in the app. */
    private static void fragments(Object of, String manager, JSONArray names) {
        try {
            Object m = Hidden.call(of, manager);
            for (Object f : (List<?>) Hidden.call(m, "getFragments")) {
                if (!(Boolean) Hidden.call(f, "isVisible")) continue;
                names.put(f.getClass().getName());
                fragments(f, "getChildFragmentManager", names);
            }
        } catch (ReflectiveOperationException e) {
            // none
        }
    }

    static Collection<Activity> activities() throws ReflectiveOperationException {
        Set<Activity> out = new LinkedHashSet<>();
        Map<?, ?> all = (Map<?, ?>) Hidden.get(Hidden.of("android.app.ActivityThread", "currentActivityThread"), "mActivities");
        for (Object r : all.values()) {
            Activity a = (Activity) Hidden.get(r, "activity");
            if (a != null) out.add(a);
        }
        return out;
    }
}
