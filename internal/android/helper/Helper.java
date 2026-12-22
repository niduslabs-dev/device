package dev.niduslabs.device;

import android.accessibilityservice.AccessibilityServiceInfo;
import android.app.UiAutomation;
import android.graphics.Point;
import android.graphics.Rect;
import android.graphics.Region;
import android.graphics.RegionIterator;
import android.os.Build;
import android.os.Bundle;
import android.os.HandlerThread;
import android.os.Looper;
import android.os.Process;
import android.os.SystemClock;
import android.util.Base64;
import android.view.Display;
import android.view.InputDevice;
import android.view.InputEvent;
import android.view.KeyCharacterMap;
import android.view.KeyEvent;
import android.view.MotionEvent;
import android.view.accessibility.AccessibilityEvent;
import android.view.accessibility.AccessibilityNodeInfo;
import android.view.accessibility.AccessibilityWindowInfo;
import java.io.BufferedReader;
import java.io.File;
import java.io.FileDescriptor;
import java.io.FileInputStream;
import java.io.FileOutputStream;
import java.io.IOException;
import java.io.InputStreamReader;
import java.io.OutputStream;
import java.lang.reflect.Method;
import java.nio.charset.StandardCharsets;
import java.util.concurrent.LinkedBlockingQueue;
import java.util.concurrent.TimeoutException;

/**
 * Reads the screen and sends input for the Device CLI. Run with app_process as the shell user.
 *
 * <p>Prints "ready PID" once connected. Each line on stdin is "ID REQUEST", where REQUEST is one of:
 *
 * <ul>
 *   <li>snapshot: the screen, once accessibility events have paused
 *   <li>peek: the screen as it is now
 *   <li>wait MS: returns at the first accessibility event since the last read began, or after MS
 *   <li>tap X Y: answers "inert" if nothing at that point takes input
 *   <li>timed-tap X Y: a tap that answers "inert MS" or "live MS", where MS is the uptime of the
 *       touch
 *   <li>refresh-rate: the display's current rate in Hz
 *   <li>hold X Y: a long press
 *   <li>text X Y TEXT: replaces the text of the field at that point. TEXT is base64 of UTF-8, or -
 *       for none
 *   <li>back
 *   <li>hide-keyboard: Back, only while a keyboard is up
 *   <li>swipe X1 Y1 X2 Y2 MS
 * </ul>
 *
 * <p>The answer is "ok ID LENGTH", "err ID LENGTH" or, for input that was never sent, "unsent ID
 * LENGTH", then a newline and LENGTH bytes. The process exits when stdin closes.
 *
 * <p>With "phone" as the second argument, reads and input are refused while the screen is off or
 * locked, and the request "check" answers whether they would be.
 */
public final class Helper {
    private static final long IDLE_MS = 100;
    private static final long IDLE_CAP_MS = 500;
    private static final long ROOT_CAP_MS = 2000;
    private static final long ROOT_POLL_MS = 25;
    private static final int MAX_DEPTH = 512;
    private static final long SWIPE_STEP_MS = 10;
    /** Well past the platform's long-press timeout of 400 ms. */
    private static final long HOLD_MS = 900;

    /** Counts accessibility events. Guarded by eventLock. */
    private long events;

    private long eventsAtRead;

    /** Whether the last snapshot was of a system dialog, which is what a touch's point refers to. */
    private boolean dialogAtRead;
    private final Object eventLock = new Object();

    /** Thrown when a request fails before any input was sent. */
    private static final class Unsent extends Exception {
        Unsent(String message) {
            super(message);
        }
    }

    /** Thrown when a read is refused. The message is for the person as it is. */
    private static final class Refused extends Exception {
        Refused(String message) {
            super(message);
        }
    }

    /** The uptime of the last touch sent by tap. */
    private long touchedAt;

    private final UiAutomation automation;
    private final Display display;
    private boolean phone;

    private Helper(UiAutomation automation, Display display) {
        this.automation = automation;
        this.display = display;
    }

    public static void main(String[] args) {
        if (args.length > 0) {
            new File(args[0]).delete();
        }
        final LinkedBlockingQueue<String> requests = new LinkedBlockingQueue<String>();
        // A separate thread watches stdin, so a blocked read of the screen cannot outlive the owner.
        new Thread() {
            @Override
            public void run() {
                try {
                    BufferedReader in =
                            new BufferedReader(
                                    new InputStreamReader(
                                            new FileInputStream(FileDescriptor.in),
                                            StandardCharsets.US_ASCII));
                    String line;
                    while ((line = in.readLine()) != null) {
                        if (!line.isEmpty()) {
                            requests.add(line);
                        }
                    }
                } catch (IOException ignored) {
                }
                Runtime.getRuntime().halt(0);
            }
        }.start();

        OutputStream out = new FileOutputStream(FileDescriptor.out);
        try {
            Helper helper = connect();
            helper.phone = args.length > 1 && args[1].equals("phone");
            out.write(("ready " + Process.myPid() + "\n").getBytes(StandardCharsets.US_ASCII));
            out.flush();
            while (true) {
                helper.answer(requests.take(), out);
            }
        } catch (Throwable error) {
            error.printStackTrace();
            Runtime.getRuntime().halt(1);
        }
    }

    private static Helper connect() throws Exception {
        if (Looper.getMainLooper() == null) {
            Looper.prepareMainLooper();
        }
        HandlerThread thread = new HandlerThread("nidus-device");
        thread.start();
        Object connection =
                Class.forName("android.app.UiAutomationConnection").getConstructor().newInstance();
        UiAutomation automation =
                UiAutomation.class
                        .getConstructor(
                                Looper.class, Class.forName("android.app.IUiAutomationConnection"))
                        .newInstance(thread.getLooper(), connection);
        UiAutomation.class.getMethod("connect").invoke(automation);
        AccessibilityServiceInfo info = automation.getServiceInfo();
        info.flags |=
                AccessibilityServiceInfo.FLAG_INCLUDE_NOT_IMPORTANT_VIEWS
                        | AccessibilityServiceInfo.FLAG_RETRIEVE_INTERACTIVE_WINDOWS;
        automation.setServiceInfo(info);
        Class<?> displays = Class.forName("android.hardware.display.DisplayManagerGlobal");
        Object manager = displays.getMethod("getInstance").invoke(null);
        Display display =
                (Display)
                        displays.getMethod("getRealDisplay", int.class)
                                .invoke(manager, Display.DEFAULT_DISPLAY);
        final Helper helper = new Helper(automation, display);
        automation.setOnAccessibilityEventListener(
                new UiAutomation.OnAccessibilityEventListener() {
                    @Override
                    public void onAccessibilityEvent(AccessibilityEvent event) {
                        synchronized (helper.eventLock) {
                            helper.events++;
                            helper.eventLock.notifyAll();
                        }
                    }
                });
        return helper;
    }

    private void answer(String request, OutputStream out) throws IOException {
        String[] fields = request.split(" ");
        String status = "ok";
        byte[] body;
        try {
            body = perform(fields).getBytes(StandardCharsets.UTF_8);
        } catch (Unsent error) {
            status = "unsent";
            body = String.valueOf(error.getMessage()).getBytes(StandardCharsets.UTF_8);
        } catch (Refused error) {
            status = "refused";
            body = String.valueOf(error.getMessage()).getBytes(StandardCharsets.UTF_8);
        } catch (Exception error) {
            status = "err";
            body = String.valueOf(error).getBytes(StandardCharsets.UTF_8);
        }
        String header = status + " " + fields[0] + " " + body.length + "\n";
        out.write(header.getBytes(StandardCharsets.US_ASCII));
        out.write(body);
        out.flush();
    }

    private String perform(String[] fields) throws Exception {
        String op = fields.length > 1 ? fields[1] : "";
        switch (op) {
            case "check":
                usableForInput();
                return "";
            case "snapshot":
                idle();
                usableForReading();
                return snapshot();
            case "peek":
                usableForReading();
                return snapshot();
            case "wait":
                await(Long.parseLong(fields[2]));
                return "";
            case "tap":
                return tap(Integer.parseInt(fields[2]), Integer.parseInt(fields[3]), 0);
            case "timed-tap":
                String answer = tap(Integer.parseInt(fields[2]), Integer.parseInt(fields[3]), 0);
                return (answer.isEmpty() ? "live" : answer) + " " + touchedAt;
            case "refresh-rate":
                return String.valueOf(display.getRefreshRate());
            case "hold":
                tap(Integer.parseInt(fields[2]), Integer.parseInt(fields[3]), HOLD_MS);
                return "";
            case "text":
                setText(Integer.parseInt(fields[2]), Integer.parseInt(fields[3]), fields[4]);
                return "";
            case "back":
                press(KeyEvent.KEYCODE_BACK, "Back");
                return "";
            case "home":
                press(KeyEvent.KEYCODE_HOME, "Home");
                return "";
            case "hide-keyboard":
                hideKeyboard();
                return "";
            case "swipe":
                swipe(
                        Integer.parseInt(fields[2]),
                        Integer.parseInt(fields[3]),
                        Integer.parseInt(fields[4]),
                        Integer.parseInt(fields[5]),
                        Long.parseLong(fields[6]));
                return "";
            default:
                throw new Unsent("unknown request");
        }
    }

    /** Why this phone can't be used now, or null if it can. Emulators always can. */
    private String unusable() {
        if (!phone) {
            return null;
        }
        if (display.getState() != Display.STATE_ON) {
            return "the phone's screen is off. Wake and unlock the phone, then try again.";
        }
        try {
            // Asks the service registry directly: WindowManagerGlobal needs app setup that a shell
            // process doesn't have on Android 16 and later.
            Object binder =
                    Class.forName("android.os.ServiceManager")
                            .getMethod("getService", String.class)
                            .invoke(null, "window");
            Object windows =
                    Class.forName("android.view.IWindowManager$Stub")
                            .getMethod("asInterface", android.os.IBinder.class)
                            .invoke(null, binder);
            boolean locked =
                    (Boolean)
                            Class.forName("android.view.IWindowManager")
                                    .getMethod("isKeyguardLocked")
                                    .invoke(windows);
            return locked ? "the phone is locked. Unlock it, then try again." : null;
        } catch (java.lang.reflect.InvocationTargetException error) {
            return "whether the phone is locked could not be checked: " + error.getCause();
        } catch (Exception error) {
            return "whether the phone is locked could not be checked: " + error;
        }
    }

    private void usableForInput() throws Unsent {
        String reason = unusable();
        if (reason != null) {
            throw new Unsent(reason);
        }
    }

    private void usableForReading() throws Refused {
        String reason = unusable();
        if (reason != null) {
            throw new Refused(reason);
        }
    }

    private void idle() throws Exception {
        try {
            automation.waitForIdle(IDLE_MS, IDLE_CAP_MS);
        } catch (TimeoutException ignored) {
        }
    }

    private void await(long limit) throws InterruptedException {
        long deadline = SystemClock.uptimeMillis() + limit;
        synchronized (eventLock) {
            long left = limit;
            while (events == eventsAtRead && left > 0) {
                eventLock.wait(left);
                left = deadline - SystemClock.uptimeMillis();
            }
        }
    }

    private String tap(int x, int y, long heldMs) throws Exception {
        boolean inert;
        try {
            // A tap during a transition can be dropped, so let the screen go quiet first.
            idle();
            usableForInput();
            AccessibilityNodeInfo root = root();
            sameDialog(root);
            inert = !takesInput(root, x, y, 0);
        } catch (Unsent error) {
            throw error;
        } catch (Exception error) {
            throw new Unsent(String.valueOf(error));
        }
        long down = SystemClock.uptimeMillis();
        touchedAt = down;
        if (!touch(down, MotionEvent.ACTION_DOWN, x, y)) {
            throw new IllegalStateException("the touch was not accepted");
        }
        if (heldMs > 0) {
            Thread.sleep(heldMs);
        }
        if (!touch(down, MotionEvent.ACTION_UP, x, y)) {
            throw new IllegalStateException("the end of the touch was not accepted");
        }
        return inert ? "inert" : "";
    }

    private void setText(int x, int y, String encoded) throws Exception {
        AccessibilityNodeInfo field;
        Bundle arguments = new Bundle();
        try {
            String text = "";
            if (!encoded.equals("-")) {
                text = new String(Base64.decode(encoded, Base64.DEFAULT), StandardCharsets.UTF_8);
            }
            arguments.putCharSequence(
                    AccessibilityNodeInfo.ACTION_ARGUMENT_SET_TEXT_CHARSEQUENCE, text);
            idle();
            usableForInput();
            AccessibilityNodeInfo root = root();
            sameDialog(root);
            field = editableAt(root, x, y, 0);
        } catch (Unsent error) {
            throw error;
        } catch (Exception error) {
            throw new Unsent("the field could not be read");
        }
        if (field == null || !field.isEnabled()) {
            throw new Unsent("that ref is not one editable field");
        }
        if (!field.performAction(AccessibilityNodeInfo.ACTION_SET_TEXT, arguments)) {
            throw new IllegalStateException("the field did not confirm the new text");
        }
    }

    /** Permission prompts, installer prompts and the system's own dialogs, such as "keeps stopping". */
    private static boolean isSystemDialog(AccessibilityNodeInfo root) {
        String owner = String.valueOf(root.getPackageName());
        return owner.equals("android")
                || owner.endsWith(".permissioncontroller")
                || owner.endsWith(".packageinstaller")
                // Permission prompts of manufacturers that don't use Android's controller.
                || owner.equals("com.lbe.security.miui")
                || owner.equals("com.coloros.securitypermission")
                || owner.equals("com.oplus.securitypermission")
                || owner.equals("com.vivo.permissionmanager");
    }

    private void sameDialog(AccessibilityNodeInfo root) throws Unsent {
        boolean now = isSystemDialog(root);
        if (now && !dialogAtRead) {
            throw new Unsent("a system dialog appeared over the app. Run see, then tap one of its buttons.");
        }
        if (!now && dialogAtRead) {
            throw new Unsent("the system dialog is gone. Run see for the screen.");
        }
    }

    /** The deepest editable node at the point. */
    private static AccessibilityNodeInfo editableAt(
            AccessibilityNodeInfo node, int x, int y, int depth) {
        int count = depth < MAX_DEPTH ? node.getChildCount() : 0;
        for (int i = count - 1; i >= 0; i--) {
            AccessibilityNodeInfo child = node.getChild(i);
            if (child != null && child.isVisibleToUser()) {
                AccessibilityNodeInfo found = editableAt(child, x, y, depth + 1);
                if (found != null) {
                    return found;
                }
            }
        }
        Rect bounds = new Rect();
        node.getBoundsInScreen(bounds);
        return node.isEditable() && bounds.contains(x, y) ? node : null;
    }

    /** A keyboard that is up takes Back for itself, so the app sees nothing. */
    private void hideKeyboard() throws Exception {
        boolean up = false;
        try {
            idle();
            usableForInput();
            root();
            for (AccessibilityWindowInfo window : automation.getWindows()) {
                up |= window.getType() == AccessibilityWindowInfo.TYPE_INPUT_METHOD;
            }
        } catch (Unsent error) {
            throw error;
        } catch (Exception error) {
            throw new Unsent(String.valueOf(error));
        }
        if (!up) {
            throw new Unsent("no keyboard is up");
        }
        press(KeyEvent.KEYCODE_BACK, "Back");
    }

    /** Presses a key such as Back or Home, once the phone is usable. */
    private void press(int keyCode, String name) throws Exception {
        try {
            idle();
        } catch (Exception error) {
            throw new Unsent(String.valueOf(error));
        }
        usableForInput();
        long down = SystemClock.uptimeMillis();
        for (int action : new int[] {KeyEvent.ACTION_DOWN, KeyEvent.ACTION_UP}) {
            KeyEvent event =
                    new KeyEvent(
                            down,
                            SystemClock.uptimeMillis(),
                            action,
                            keyCode,
                            0,
                            0,
                            KeyCharacterMap.VIRTUAL_KEYBOARD,
                            0,
                            KeyEvent.FLAG_FROM_SYSTEM,
                            InputDevice.SOURCE_KEYBOARD);
            if (!inject(event)) {
                throw new IllegalStateException("the " + name + " key was not accepted");
            }
        }
    }

    private void swipe(int x1, int y1, int x2, int y2, long duration) throws Exception {
        usableForInput();
        long down = SystemClock.uptimeMillis();
        if (!touch(down, MotionEvent.ACTION_DOWN, x1, y1)) {
            throw new IllegalStateException("the touch was not accepted");
        }
        long elapsed;
        while ((elapsed = SystemClock.uptimeMillis() - down) < duration) {
            float part = (float) elapsed / duration;
            touch(down, MotionEvent.ACTION_MOVE, x1 + (x2 - x1) * part, y1 + (y2 - y1) * part);
            Thread.sleep(SWIPE_STEP_MS);
        }
        if (!touch(down, MotionEvent.ACTION_UP, x2, y2)) {
            throw new IllegalStateException("the end of the swipe was not accepted");
        }
    }

    private boolean touch(long down, int action, float x, float y) {
        MotionEvent event = MotionEvent.obtain(down, SystemClock.uptimeMillis(), action, x, y, 0);
        event.setSource(InputDevice.SOURCE_TOUCHSCREEN);
        try {
            return inject(event);
        } finally {
            event.recycle();
        }
    }

    /**
     * Waits until the event is handled, without waiting for the animations it starts where the
     * platform allows that.
     */
    private boolean inject(InputEvent event) {
        if (injectWithoutAnimations == null) {
            return automation.injectInputEvent(event, true);
        }
        try {
            return (Boolean) injectWithoutAnimations.invoke(automation, event, true, false);
        } catch (java.lang.reflect.InvocationTargetException error) {
            throw new IllegalStateException(error.getCause());
        } catch (IllegalAccessException error) {
            throw new IllegalStateException(error);
        }
    }

    private static final Method injectWithoutAnimations = findInject();

    private static Method findInject() {
        try {
            return UiAutomation.class.getMethod(
                    "injectInputEvent", InputEvent.class, boolean.class, boolean.class);
        } catch (NoSuchMethodException error) {
            return null;
        }
    }

    private static boolean takesInput(AccessibilityNodeInfo node, int x, int y, int depth) {
        Rect bounds = new Rect();
        node.getBoundsInScreen(bounds);
        if (bounds.contains(x, y) && takesTouch(node)) {
            return true;
        }
        int count = depth < MAX_DEPTH ? node.getChildCount() : 0;
        for (int i = 0; i < count; i++) {
            AccessibilityNodeInfo child = node.getChild(i);
            if (child != null && child.isVisibleToUser() && takesInput(child, x, y, depth + 1)) {
                return true;
            }
        }
        return false;
    }

    private AccessibilityNodeInfo root() throws Exception {
        long deadline = SystemClock.uptimeMillis() + ROOT_CAP_MS;
        AccessibilityNodeInfo root;
        while (true) {
            // The accessibility cache is updated by events and can lag behind the screen.
            clearCache();
            root = automation.getRootInActiveWindow();
            if (root != null) {
                return root;
            }
            if (SystemClock.uptimeMillis() >= deadline) {
                throw new IllegalStateException("no active window");
            }
            Thread.sleep(ROOT_POLL_MS);
        }
    }

    private void clearCache() throws Exception {
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.UPSIDE_DOWN_CAKE) {
            if (!automation.clearCache()) {
                throw new IllegalStateException("could not clear the accessibility cache");
            }
            return;
        }
        // Android 13 has no UiAutomation.clearCache, only the hidden call that it wraps later on.
        Class<?> clients = Class.forName("android.view.accessibility.AccessibilityInteractionClient");
        Object client = clients.getMethod("getInstance").invoke(null);
        Object connection = UiAutomation.class.getMethod("getConnectionId").invoke(automation);
        clients.getMethod("clearCache", int.class).invoke(client, connection);
    }

    private String snapshot() throws Exception {
        synchronized (eventLock) {
            eventsAtRead = events;
        }
        AccessibilityNodeInfo root = root();
        Point size = new Point();
        display.getRealSize(size);
        StringBuilder xml = new StringBuilder(64 * 1024);
        dialogAtRead = isSystemDialog(root);
        xml.append("<hierarchy rotation=\"").append(display.getRotation()).append('"');
        attribute(xml, "package", root.getPackageName());
        attribute(xml, "window", String.valueOf(root.getWindowId()));
        if (dialogAtRead) {
            xml.append(" system-dialog=\"true\"");
        }
        xml.append('>');
        write(xml, root, size, 0);
        for (AccessibilityWindowInfo window : automation.getWindows()) {
            if (window.getType() == AccessibilityWindowInfo.TYPE_INPUT_METHOD) {
                // The window can be much larger than the keyboard. Its region is what takes touches.
                Region region = new Region();
                window.getRegionInScreen(region);
                RegionIterator parts = new RegionIterator(region);
                Rect bounds = new Rect();
                while (parts.next(bounds)) {
                    if (bounds.intersect(0, 0, size.x, size.y)) {
                        xml.append("<node class=\"keyboard\"");
                        bounds(xml, bounds);
                        xml.append("/>");
                    }
                }
            }
        }
        return xml.append("</hierarchy>").toString();
    }

    private static void write(StringBuilder xml, AccessibilityNodeInfo node, Point size, int depth) {
        Rect bounds = new Rect();
        node.getBoundsInScreen(bounds);
        bounds.intersect(0, 0, size.x, size.y);
        xml.append("<node");
        attribute(xml, "text", node.getText());
        attribute(xml, "resource-id", node.getViewIdResourceName());
        attribute(xml, "class", node.getClassName());
        attribute(xml, "content-desc", node.getContentDescription());
        if (node.isEditable()) {
            xml.append(" editable=\"true\"");
            attribute(xml, "hint", node.getHintText());
            if (node.isShowingHintText()) {
                xml.append(" showing-hint=\"true\"");
            }
        }
        if (node.isPassword() || node.isEditable() || isEditText(node)) {
            xml.append(" password=\"").append(node.isPassword()).append('"');
        }
        if (node.isCheckable()) {
            xml.append(" checked=\"").append(node.isChecked()).append('"');
        }
        if (isTab(node)) {
            xml.append(" tab=\"true\"");
        }
        if (node.isSelected()) {
            xml.append(" selected=\"true\"");
        }
        if (takesTouch(node)) {
            xml.append(" takes=\"true\"");
        }
        xml.append(" drawing-order=\"").append(node.getDrawingOrder()).append('"');
        bounds(xml, bounds);
        xml.append('>');
        int count = depth < MAX_DEPTH ? node.getChildCount() : 0;
        for (int i = 0; i < count; i++) {
            AccessibilityNodeInfo child = node.getChild(i);
            if (child != null && child.isVisibleToUser()) {
                write(xml, child, size, depth + 1);
            }
        }
        xml.append("</node>");
    }

    private static boolean isEditText(AccessibilityNodeInfo node) {
        CharSequence name = node.getClassName();
        return name != null && name.toString().contains("EditText");
    }

    /** Material's navigation bars and React Native both mark a tab with its role description. */
    private static boolean isTab(AccessibilityNodeInfo node) {
        CharSequence role = node.getExtras().getCharSequence("AccessibilityNodeInfo.roleDescription");
        return role != null && role.toString().equalsIgnoreCase("tab");
    }

    private static void bounds(StringBuilder xml, Rect bounds) {
        xml.append(" bounds=\"[").append(bounds.left).append(',').append(bounds.top);
        xml.append("][").append(bounds.right).append(',').append(bounds.bottom).append("]\"");
    }

    private static boolean takesTouch(AccessibilityNodeInfo node) {
        return node.isClickable()
                || node.isLongClickable()
                || node.isCheckable()
                || node.isEditable();
    }

    private static void attribute(StringBuilder xml, String name, CharSequence value) {
        xml.append(' ').append(name).append("=\"");
        int length = value == null ? 0 : value.length();
        for (int i = 0; i < length; ) {
            int c = Character.codePointAt(value, i);
            i += Character.charCount(c);
            if (c == '&') {
                xml.append("&amp;");
            } else if (c == '<') {
                xml.append("&lt;");
            } else if (c == '>') {
                xml.append("&gt;");
            } else if (c == '"') {
                xml.append("&quot;");
            } else if (c == '\n' || c == '\r' || c == '\t') {
                xml.append("&#").append(c).append(';');
            } else if (c < 0x20 || (c >= 0xD800 && c <= 0xDFFF) || c == 0xFFFE || c == 0xFFFF) {
                xml.append('.');
            } else {
                xml.appendCodePoint(c);
            }
        }
        xml.append('"');
    }
}
