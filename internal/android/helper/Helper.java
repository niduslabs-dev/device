package dev.niduslabs.device;

import android.accessibilityservice.AccessibilityServiceInfo;
import android.app.Instrumentation;
import android.app.UiAutomation;
import android.content.pm.PackageManager;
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
import android.text.InputType;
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
import java.util.ArrayList;
import java.util.Collections;
import java.util.Comparator;
import java.util.HashSet;
import java.util.List;
import java.util.Locale;
import java.util.Objects;
import java.util.Set;
import java.util.concurrent.LinkedBlockingQueue;
import java.util.concurrent.TimeUnit;
import java.util.concurrent.TimeoutException;
import java.util.concurrent.locks.ReentrantLock;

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
 *   <li>keys: "none" if no software keyboard is up. Else a line about the field with the focus,
 *       "no-field", "letters" or "no-letters", and then the labelled keys
 *   <li>taps GAP X,Y,HOLD[,key] ...: a run of taps, GAP ms from the start of one to the start of the next.
 *       HOLD is how long a tap stays down in ms, or 0 for an ordinary one. "key" marks a tap on a key
 *       that the last keys request returned. "0,0,0,press,KEY" presses a key for the focused field in
 *       place of a touch, where KEY is a character's code point or "delete". Answers in lines: "inert"
 *       if no point takes input, else "live"; the uptime of each touch that was sent; and, if the
 *       run stopped early, why
 *   <li>refresh-rate: the display's current rate in Hz
 *   <li>hold X Y: a long press
 *   <li>text X Y TEXT: gives the field at that point the focus, if it doesn't have it, and replaces
 *       its text. TEXT is base64 of UTF-8, or - for none
 *   <li>back
 *   <li>hide-keyboard: Back, only while a keyboard is up
 *   <li>swipe X1 Y1 X2 Y2 MS
 * </ul>
 *
 * <p>The answer is "ok ID LENGTH", "err ID LENGTH" or, for input that was never sent, "unsent ID
 * LENGTH", then a newline and LENGTH bytes. For text it can also be "untyped ID LENGTH": the field was
 * given the focus and no text. The process exits when stdin closes.
 *
 * <p>With "phone" as the second argument, reads and input are refused while the screen is off or
 * locked, and the request "check" answers whether they would be.
 */
public final class Helper {
    private static final long IDLE_MS = 100;
    private static final long IDLE_CAP_MS = 500;
    private static final long ROOT_CAP_MS = 2000;
    /** Well past an app's opening animation, which takes about 0.6 s. */
    private static final long REST_CAP_MS = 1500;
    private static final long ROOT_POLL_MS = 25;
    private static final int MAX_DEPTH = 512;
    private static final long SWIPE_STEP_MS = 10;
    /** Well past the platform's long-press timeout of 400 ms. */
    private static final long HOLD_MS = 900;

    /** How long an ordinary tap of a run stays down, if its gap has room for that. */
    private static final long PRESS_MS = 50;
    /**
     * How long before a tap of a run is due the screen is checked. The check waits for the app's main
     * thread, which takes up to a frame or so while the app draws the last tap.
     */
    private static final long CHECK_LEAD_MS = 20;
    private static final long WINDOWS_CAP_MS = 1000;
    /** A run stops once the app has held it up for this long in all. */
    private static final long BEHIND_CAP_MS = 3000;

    /** An action that fails after this long had no answer. Android gives up on one after 5 s. */
    private static final long FROZEN_MS = 4000;

    private static final String TOUCH_MODE_PERMISSION = "android.permission.MODIFY_TOUCH_MODE_STATE";

    /** How long the end of the session waits for a field that is being typed into. */
    private static final long EXIT_CAP_MS = 2000;

    /** Held while a field is given the focus and its text, and until touch mode is back. */
    private static final ReentrantLock typing = new ReentrantLock();

    /** Whether giving a field the focus may have ended touch mode, or still may once a frozen app goes on. */
    private static volatile boolean touchModeOwed;

    /** Whether the app answered after it was asked to focus a field, so it is done with that. */
    private boolean appAnswered;

    /** Counts accessibility events. Guarded by eventLock. */
    private long events;

    private long eventsAtRead;

    /** Whether the last snapshot was of a system dialog, which is what a touch's point refers to. */
    private boolean dialogAtRead;
    private final Object eventLock = new Object();

    /** The windows on screen when a run of taps began, or null outside a run. */
    private volatile Set<Integer> knownWindows;

    /** Whether a window that wasn't there when the run began has announced itself. */
    private volatile boolean windowOpened;

    /** Thrown when a request fails before any input was sent. */
    private static final class Unsent extends Exception {
        Unsent(String message) {
            super(message);
        }
    }

    /** Thrown when a field was given the focus and its text was then not set. */
    private static final class Untyped extends Exception {
        Untyped(String message) {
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

    /** The keys of the software keyboard that the last keys request returned. */
    private final List<AccessibilityNodeInfo> keysAtRead = new ArrayList<AccessibilityNodeInfo>();
    /** The place and label of the keys for characters, and the focused field, from the same read. */
    private final Set<String> charactersAtRead = new HashSet<String>();
    private AccessibilityNodeInfo fieldAtRead;

    /** The field that has the focus while a run presses keys. */
    private AccessibilityNodeInfo pressField;

    /** The keyboard's window when a run of taps began, or -1. */
    private int keyboard = -1;

    /** The last wait for windows to stop moving, which can outlast its cap. */
    private Thread resting;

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
                try {
                    typing.tryLock(EXIT_CAP_MS, TimeUnit.MILLISECONDS);
                } catch (InterruptedException ignored) {
                }
                if (touchModeOwed) {
                    touchModeOn();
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
                        Set<Integer> known = helper.knownWindows;
                        if (known != null
                                && event.getEventType()
                                        == AccessibilityEvent.TYPE_WINDOW_STATE_CHANGED
                                && event.getWindowId() >= 0
                                && !known.contains(event.getWindowId())) {
                            helper.windowOpened = true;
                        }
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
        } catch (Untyped error) {
            status = "untyped";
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
        if (touchModeOwed) {
            touchModeOn();
        }
        switch (op) {
            case "check":
                usableForInput();
                return "";
            case "snapshot":
                windowsAtRestCapped();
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
            case "keys":
                usableForReading();
                return keys();
            case "taps":
                return taps(fields);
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
            Object windows = windowManager();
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

    private static Object windowManager() throws ReflectiveOperationException {
        // Asks the service registry directly: WindowManagerGlobal needs app setup that a shell
        // process doesn't have on Android 16 and later.
        Object binder =
                Class.forName("android.os.ServiceManager")
                        .getMethod("getService", String.class)
                        .invoke(null, "window");
        return Class.forName("android.view.IWindowManager$Stub")
                .getMethod("asInterface", android.os.IBinder.class)
                .invoke(null, binder);
    }

    /**
     * Waits until windows have stopped moving, for at most the 5 s that Android allows. While one slides
     * in, its views already report where they will end up, so a touch there lands on something else.
     */
    private static void windowsAtRest() throws ReflectiveOperationException {
        Class.forName("android.view.IWindowManager")
                .getMethod("syncInputTransactions", boolean.class)
                .invoke(windowManager(), true);
    }

    /**
     * Waits until windows have stopped moving, but not longer than a read may take. The call itself can't
     * be interrupted, so a thread makes it.
     */
    private void windowsAtRestCapped() throws InterruptedException {
        if (resting == null || !resting.isAlive()) {
            resting =
                    new Thread() {
                        @Override
                        public void run() {
                            try {
                                windowsAtRest();
                            } catch (ReflectiveOperationException ignored) {
                            }
                        }
                    };
            resting.start();
        }
        resting.join(REST_CAP_MS);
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

    /** A tap of a run, and what is under its point. */
    private static final class RunTap {
        int x;
        int y;
        long held;
        /** Whether it is for a key of the software keyboard. */
        boolean key;
        /** The key's label when it was picked. A refresh overwrites the one in target. */
        String label;
        /** Whether an earlier tap of the run is at the same place. */
        boolean again;
        /** What is pressed for the focused field in place of a touch, or null. */
        KeyEvent[] press;
        /** Whether a touch follows the key press, or nothing. */
        boolean lastPress;
        /** The control at the point, else the deepest view there, or null if there is none. */
        AccessibilityNodeInfo target;
        int window;
    }

    /**
     * Sends a run of taps. Each has its time from the start of the run, so delays don't add up. Before
     * each one the screen is checked, and the run ends if its key went.
     */
    private String taps(String[] fields) throws Exception {
        long gap;
        RunTap[] taps;
        int focused;
        boolean live = false;
        boolean pressing = false;
        try {
            gap = Long.parseLong(fields[2]);
            taps = new RunTap[fields.length - 3];
            for (int i = 0; i < taps.length; i++) {
                String[] parts = fields[i + 3].split(",");
                taps[i] = new RunTap();
                taps[i].x = Integer.parseInt(parts[0]);
                taps[i].y = Integer.parseInt(parts[1]);
                taps[i].held = Long.parseLong(parts[2]);
                taps[i].key = parts.length == 4;
                if (parts.length > 4) {
                    taps[i].press = pressOf(parts[4]);
                    if (taps[i].press == null) {
                        throw new Unsent("tap " + (i + 1) + " is for a character that has no key of its own. Use type for it.");
                    }
                    pressing = true;
                }
            }
            idle();
            windowsAtRest();
            usableForInput();
            List<AccessibilityWindowInfo> windows = settledWindows(taps);
            focused = focusedWindow(windows);
            keyboard = keyboardWindow(windows);
            if (pressing) {
                pressField = focusedField();
                if (pressField == null) {
                    throw new Unsent("no text field has the focus. Tap the field first.");
                }
                if (keyboard < 0) {
                    throw new Unsent("the keyboard has closed. Run see for the screen.");
                }
            }
            windowOpened = false;
            Set<Integer> known = new HashSet<Integer>();
            for (AccessibilityWindowInfo window : windows) {
                known.add(window.getId());
            }
            knownWindows = known;
            for (int i = 0; i < taps.length; i++) {
                taps[i].lastPress =
                        taps[i].press != null && (i == taps.length - 1 || taps[i + 1].press == null);
                live |= findTarget(taps, i, windows);
            }
            String gone = gone(taps[0], focused);
            if (gone != null) {
                throw new Unsent(gone);
            }
        } catch (Unsent error) {
            knownWindows = null;
            throw error;
        } catch (Exception error) {
            knownWindows = null;
            throw new Unsent(String.valueOf(error));
        }
        try {
            return (live ? "live" : "inert") + "\n" + send(taps, gap, focused);
        } finally {
            knownWindows = null;
        }
    }

    /** Sends the taps and returns the uptime of each, then on a line of its own why it stopped, if it did. */
    private String send(RunTap[] taps, long gap, int focused) throws Exception {
        StringBuilder sent = new StringBuilder();
        // A short gap also needs time for the check after the finger is up.
        long press = Math.min(PRESS_MS, gap / 3);
        long due = SystemClock.uptimeMillis();
        long last = 0;
        long behind = 0;
        for (int i = 0; i < taps.length; i++) {
            RunTap tap = taps[i];
            if (i > 0) {
                sleepUntil(due - CHECK_LEAD_MS);
                if (taps[i - 1].key && !tap.key) {
                    // Waits for the keyboard, or its key could reach the field after the app's own.
                    taps[i - 1].target.refresh();
                }
                String gone = behind > BEHIND_CAP_MS ? "the app is too slow for these taps" : gone(tap, focused);
                if (gone != null) {
                    return sent + "\n" + gone;
                }
                sleepUntil(due);
                // Taps that catch up with the schedule still keep apart.
                if (taps[i - 1].held == 0) {
                    sleepUntil(last + gap * 2 / 3);
                }
            }
            long down = SystemClock.uptimeMillis();
            behind = Math.max(behind, down - due);
            String count = "tap " + (i + 1) + " of " + taps.length;
            try {
                if (!deliver(down, MotionEvent.ACTION_DOWN, tap)) {
                    throw new IllegalStateException("the touch was not accepted");
                }
            } catch (IllegalStateException error) {
                throw new IllegalStateException(count + ", with " + i + " sent before it: " + error.getMessage());
            }
            sent.append(i == 0 ? "" : " ").append(down);
            last = down;
            sleepUntil(down + (tap.held > 0 ? tap.held : press));
            boolean lifted;
            String problem = "the end of the touch was not accepted";
            try {
                lifted = deliver(down, MotionEvent.ACTION_UP, tap);
            } catch (IllegalStateException error) {
                lifted = false;
                problem = String.valueOf(error.getMessage());
            }
            if (!lifted) {
                try {
                    deliver(down, MotionEvent.ACTION_CANCEL, tap);
                } catch (IllegalStateException ignored) {
                }
                // A window that closes under the finger takes no end of the touch.
                String gone = gone(tap, focused);
                if (gone == null || i == taps.length - 1) {
                    throw new IllegalStateException(count + ", with " + i + " sent before it: " + problem);
                }
                return sent + "\n" + gone;
            }
            // After a hold the pause counts from when the finger really went up.
            due = tap.held > 0 ? SystemClock.uptimeMillis() + gap : due + gap;
        }
        return sent.toString();
    }

    /**
     * Sends a touch of a run and waits only until the app has it, because the app can take a frame to
     * handle it. The check before the next tap waits for the app.
     */
    private boolean deliver(long down, int action, RunTap tap) {
        if (tap.press != null) {
            if (action == MotionEvent.ACTION_CANCEL) {
                return true;
            }
            KeyEvent key = tap.press[action == MotionEvent.ACTION_DOWN ? 0 : 1];
            KeyEvent event =
                    new KeyEvent(
                            down,
                            SystemClock.uptimeMillis(),
                            key.getAction(),
                            key.getKeyCode(),
                            0,
                            key.getMetaState(),
                            KeyCharacterMap.VIRTUAL_KEYBOARD,
                            key.getScanCode(),
                            0,
                            InputDevice.SOURCE_KEYBOARD);
            // A button tapped next could be ahead of the key unless the app has handled it.
            return tap.lastPress && action == MotionEvent.ACTION_UP ? inject(event) : injectDelivered(event);
        }
        MotionEvent event = MotionEvent.obtain(down, SystemClock.uptimeMillis(), action, tap.x, tap.y, 0);
        event.setSource(InputDevice.SOURCE_TOUCHSCREEN);
        try {
            return injectDelivered(event);
        } finally {
            event.recycle();
        }
    }

    /** Waits until the event is delivered where the platform allows that, else until it is handled. */
    private boolean injectDelivered(InputEvent event) {
        if (injectDelivered == null) {
            return inject(event);
        }
        try {
            return (Boolean) injectDelivered.invoke(inputManager, event, INJECT_WAIT_FOR_RESULT);
        } catch (java.lang.reflect.InvocationTargetException error) {
            throw new IllegalStateException(error.getCause());
        } catch (IllegalAccessException error) {
            throw new IllegalStateException(error);
        }
    }

    /** InputEventInjectionSync.WAIT_FOR_RESULT: until the event is delivered, not until it is handled. */
    private static final int INJECT_WAIT_FOR_RESULT = 1;

    private static final Object inputManager = findInputManager();
    private static final Method injectDelivered = findInjectDelivered();

    /** Android 14 moved the hidden calls of InputManager to InputManagerGlobal. */
    private static Object findInputManager() {
        for (String name :
                new String[] {
                    "android.hardware.input.InputManagerGlobal",
                    "android.hardware.input.InputManager"
                }) {
            try {
                return Class.forName(name).getMethod("getInstance").invoke(null);
            } catch (ReflectiveOperationException ignored) {
            }
        }
        return null;
    }

    private static Method findInjectDelivered() {
        try {
            return inputManager == null
                    ? null
                    : inputManager
                            .getClass()
                            .getMethod("injectInputEvent", InputEvent.class, int.class);
        } catch (NoSuchMethodException error) {
            return null;
        }
    }

    private static void sleepUntil(long uptime) throws InterruptedException {
        long left = uptime - SystemClock.uptimeMillis();
        if (left > 0) {
            Thread.sleep(left);
        }
    }

    /**
     * The windows, once the active one, which is the one that gets printed, is on top at every tap. A
     * window that is still opening can be active while a touch would go to the one under it.
     */
    private List<AccessibilityWindowInfo> settledWindows(RunTap[] taps) throws Exception {
        long deadline = SystemClock.uptimeMillis() + WINDOWS_CAP_MS;
        while (true) {
            AccessibilityNodeInfo root = root();
            sameDialog(root);
            int active = root.getWindowId();
            List<AccessibilityWindowInfo> windows = automation.getWindows();
            boolean settled = true;
            for (RunTap tap : taps) {
                if (tap.press != null) {
                    continue;
                }
                AccessibilityWindowInfo window = windowAt(windows, tap.x, tap.y);
                settled &=
                        window != null
                                && (tap.key
                                        ? window.getType() == AccessibilityWindowInfo.TYPE_INPUT_METHOD
                                        : window.getId() == active);
            }
            if (settled) {
                return windows;
            }
            if (SystemClock.uptimeMillis() >= deadline) {
                throw new Unsent(
                        "the app's window is not where you want to tap. Another one is over it, or it moved. Run see for the screen.");
            }
            Thread.sleep(ROOT_POLL_MS);
        }
    }

    /** Fills in what is under a tap's point, and answers whether it takes input. */
    private boolean findTarget(RunTap[] taps, int index, List<AccessibilityWindowInfo> windows)
            throws Unsent {
        RunTap tap = taps[index];
        if (tap.press != null) {
            return true;
        }
        for (int i = 0; i < index; i++) {
            if (taps[i].press == null && taps[i].x == tap.x && taps[i].y == tap.y) {
                tap.target = taps[i].target;
                tap.window = taps[i].window;
                tap.label = taps[i].label;
                tap.again = true;
                return tap.target != null && takesTouch(tap.target);
            }
        }
        AccessibilityWindowInfo window = windowAt(windows, tap.x, tap.y);
        tap.window = window.getId();
        if (tap.key) {
            for (AccessibilityNodeInfo key : keysAtRead) {
                Rect bounds = new Rect();
                key.getBoundsInScreen(bounds);
                if (bounds.centerX() == tap.x && bounds.centerY() == tap.y) {
                    tap.target = key;
                    tap.label = keyLabel(key);
                    return true;
                }
            }
            throw new Unsent("the keyboard changed. Run see, then try again.");
        }
        tap.target = targetAt(window.getRoot(), tap.x, tap.y);
        return tap.target != null && takesTouch(tap.target);
    }

    /**
     * Why a tap must not be sent, or null. It reads the list of windows and one view, never the whole
     * screen, unless that view is gone.
     */
    private String gone(RunTap tap, int focused) {
        try {
            String unusable = unusable();
            if (unusable != null) {
                return unusable;
            }
            if (windowOpened) {
                return "another window opened";
            }
            clearCache();
            List<AccessibilityWindowInfo> windows = automation.getWindows();
            if ((tap.key || tap.press != null) && keyboardWindow(windows) != keyboard) {
                return "the keyboard closed";
            }
            if (tap.press != null) {
                if (focusedWindow(windows) != focused) {
                    return "another window is in front";
                }
                boolean there = pressField.refresh() && pressField.isFocused() && pressField.isEditable();
                return there ? null : "the text field lost the focus";
            }
            AccessibilityWindowInfo window = windowAt(windows, tap.x, tap.y);
            if (window == null || window.getId() != tap.window) {
                return "another window is where the next tap would land";
            }
            if (focusedWindow(windows) != focused) {
                return "another window is in front";
            }
            if (tap.target == null || onTarget(tap)) {
                return null;
            }
            // An app can replace a key with an equal one each time it redraws.
            AccessibilityNodeInfo now = targetAt(window.getRoot(), tap.x, tap.y);
            if (now == null || !sameTarget(tap, now)) {
                return tap.key ? "the keyboard closed or changed" : "what the next tap is for moved or went away";
            }
            tap.target = now;
            return null;
        } catch (Exception error) {
            return "the screen could not be checked: " + error;
        }
    }

    /** An app's control may change its label, as a counter does. A key may not. */
    private boolean onTarget(RunTap tap) throws Exception {
        if (!tap.target.refresh() || !tap.target.isVisibleToUser()) {
            return false;
        }
        if (tap.key && !sameKey(tap, tap.target)) {
            return false;
        }
        Rect bounds = new Rect();
        tap.target.getBoundsInScreen(bounds);
        return bounds.contains(tap.x, tap.y);
    }

    private boolean sameTarget(RunTap tap, AccessibilityNodeInfo now) throws Exception {
        if (!tap.key) {
            return same(now, tap.target);
        }
        return same(now.getClassName(), tap.target.getClassName())
                && same(now.getViewIdResourceName(), tap.target.getViewIdResourceName())
                && sameKey(tap, now);
    }

    /**
     * Whether a key is still the one that was picked. The same view can stand for something else on the
     * next page of a keyboard, so its label counts. Shift changes only the case of the letters.
     */
    private boolean sameKey(RunTap tap, AccessibilityNodeInfo now) throws Exception {
        return keyLabel(now).equalsIgnoreCase(tap.label) || tap.again && samePage();
    }

    /**
     * Whether the focus and every key for a character are as they were read, but for their case. Then a key
     * with another label that the run has tapped is one that changes its own, such as Shift.
     */
    private boolean samePage() throws Exception {
        if (charactersAtRead.isEmpty() || !Objects.equals(focusedField(), fieldAtRead)) {
            return false;
        }
        Set<String> now = characters(readKeys(keyboardOf(automation.getWindows())));
        return now.containsAll(charactersAtRead);
    }

    /** The place and lower-case label of each key for a character. */
    private static Set<String> characters(List<AccessibilityNodeInfo> keys) {
        Set<String> found = new HashSet<String>();
        for (AccessibilityNodeInfo key : keys) {
            String label = keyLabel(key);
            if (label.codePointCount(0, label.length()) == 1) {
                Rect bounds = new Rect();
                key.getBoundsInScreen(bounds);
                found.add(bounds.flattenToString() + " " + label.toLowerCase(Locale.ROOT));
            }
        }
        return found;
    }

    /** The two events of a key that types the character by itself, or null if none does. */
    private static KeyEvent[] pressOf(String key) {
        if (key.equals("delete")) {
            return new KeyEvent[] {
                new KeyEvent(KeyEvent.ACTION_DOWN, KeyEvent.KEYCODE_DEL),
                new KeyEvent(KeyEvent.ACTION_UP, KeyEvent.KEYCODE_DEL)
            };
        }
        KeyEvent[] events =
                KeyCharacterMap.load(KeyCharacterMap.VIRTUAL_KEYBOARD)
                        .getEvents(Character.toChars(Integer.parseInt(key)));
        return events != null && events.length == 2 ? events : null;
    }

    /** The editable field that has the focus in the active window, or null. */
    private AccessibilityNodeInfo focusedField() throws Exception {
        AccessibilityNodeInfo root = root();
        AccessibilityNodeInfo field = root.findFocus(AccessibilityNodeInfo.FOCUS_INPUT);
        return field != null && field.isEditable() ? field : null;
    }

    private static String describeField(AccessibilityNodeInfo field) {
        if (field == null) {
            return "no-field";
        }
        // A field that doesn't say what it takes has type 0.
        int kind = field.getInputType() & InputType.TYPE_MASK_CLASS;
        return kind == InputType.TYPE_CLASS_TEXT || kind == 0 ? "letters" : "no-letters";
    }

    private static String keyLabel(AccessibilityNodeInfo key) {
        CharSequence label = key.getContentDescription();
        return String.valueOf(label == null || label.length() == 0 ? key.getText() : label);
    }

    /** The software keyboard's keys that have a label and take touches. Remembers them for taps. */
    private String keys() throws Exception {
        windowsAtRestCapped();
        idle();
        fieldAtRead = focusedField();
        keysAtRead.clear();
        charactersAtRead.clear();
        AccessibilityWindowInfo keyboard = keyboardOf(automation.getWindows());
        if (keyboard == null) {
            return "none";
        }
        keysAtRead.addAll(readKeys(keyboard));
        charactersAtRead.addAll(characters(keysAtRead));
        StringBuilder xml = new StringBuilder(describeField(fieldAtRead) + "\n<hierarchy>");
        for (AccessibilityNodeInfo key : keysAtRead) {
            Rect bounds = new Rect();
            key.getBoundsInScreen(bounds);
            xml.append("<node");
            attribute(xml, "class", "key");
            attribute(xml, "content-desc", keyLabel(key));
            attribute(xml, "takes", "true");
            bounds(xml, bounds);
            xml.append("/>");
        }
        return xml.append("</hierarchy>").toString();
    }

    private static AccessibilityWindowInfo keyboardOf(List<AccessibilityWindowInfo> windows) {
        AccessibilityWindowInfo keyboard = null;
        for (AccessibilityWindowInfo window : windows) {
            if (window.getType() == AccessibilityWindowInfo.TYPE_INPUT_METHOD) {
                keyboard = window;
            }
        }
        return keyboard;
    }

    private static List<AccessibilityNodeInfo> readKeys(AccessibilityWindowInfo keyboard) {
        AccessibilityNodeInfo root = keyboard == null ? null : keyboard.getRoot();
        if (root == null) {
            throw new IllegalStateException("the keyboard can't be read");
        }
        Region region = new Region();
        keyboard.getRegionInScreen(region);
        List<AccessibilityNodeInfo> found = new ArrayList<AccessibilityNodeInfo>();
        findKeys(found, root, region, 0);
        return found;
    }

    private static void findKeys(
            List<AccessibilityNodeInfo> found, AccessibilityNodeInfo node, Region region, int depth) {
        Rect bounds = new Rect();
        node.getBoundsInScreen(bounds);
        String label = keyLabel(node);
        if (takesTouch(node) && !label.isEmpty() && !label.equals("null") && region.contains(bounds.centerX(), bounds.centerY())) {
            found.add(node);
        }
        int count = depth < MAX_DEPTH ? node.getChildCount() : 0;
        for (int i = 0; i < count; i++) {
            AccessibilityNodeInfo child = node.getChild(i);
            if (child != null && child.isVisibleToUser()) {
                findKeys(found, child, region, depth + 1);
            }
        }
    }

    private static int keyboardWindow(List<AccessibilityWindowInfo> windows) {
        for (AccessibilityWindowInfo window : windows) {
            if (window.getType() == AccessibilityWindowInfo.TYPE_INPUT_METHOD) {
                return window.getId();
            }
        }
        return -1;
    }

    private static boolean same(AccessibilityNodeInfo a, AccessibilityNodeInfo b) {
        return same(a.getClassName(), b.getClassName())
                && same(a.getViewIdResourceName(), b.getViewIdResourceName())
                && same(a.getText(), b.getText())
                && same(a.getContentDescription(), b.getContentDescription());
    }

    private static boolean same(CharSequence a, CharSequence b) {
        return String.valueOf(a).equals(String.valueOf(b));
    }

    private static int focusedWindow(List<AccessibilityWindowInfo> windows) {
        for (AccessibilityWindowInfo window : windows) {
            if (window.isFocused()) {
                return window.getId();
            }
        }
        return -1;
    }

    /** The topmost window that takes a touch at the point. */
    private static AccessibilityWindowInfo windowAt(
            List<AccessibilityWindowInfo> windows, int x, int y) {
        AccessibilityWindowInfo top = null;
        Region region = new Region();
        for (AccessibilityWindowInfo window : windows) {
            window.getRegionInScreen(region);
            if (region.contains(x, y) && (top == null || window.getLayer() > top.getLayer())) {
                top = window;
            }
        }
        return top;
    }

    /** The control drawn last at the point, else the deepest view there. */
    private static AccessibilityNodeInfo targetAt(AccessibilityNodeInfo root, int x, int y) {
        if (root == null) {
            return null;
        }
        AccessibilityNodeInfo control = nodeAt(root, x, y, true, 0);
        return control != null ? control : nodeAt(root, x, y, false, 0);
    }

    private static AccessibilityNodeInfo nodeAt(
            AccessibilityNodeInfo node, int x, int y, boolean control, int depth) {
        List<AccessibilityNodeInfo> children = new ArrayList<AccessibilityNodeInfo>();
        int count = depth < MAX_DEPTH ? node.getChildCount() : 0;
        for (int i = count - 1; i >= 0; i--) {
            AccessibilityNodeInfo child = node.getChild(i);
            if (child != null && child.isVisibleToUser()) {
                children.add(child);
            }
        }
        Collections.sort(
                children,
                new Comparator<AccessibilityNodeInfo>() {
                    @Override
                    public int compare(AccessibilityNodeInfo a, AccessibilityNodeInfo b) {
                        return b.getDrawingOrder() - a.getDrawingOrder();
                    }
                });
        for (AccessibilityNodeInfo child : children) {
            AccessibilityNodeInfo found = nodeAt(child, x, y, control, depth + 1);
            if (found != null) {
                return found;
            }
        }
        Rect bounds = new Rect();
        node.getBoundsInScreen(bounds);
        return bounds.contains(x, y) && (!control || takesTouch(node)) ? node : null;
    }

    private void setText(int x, int y, String encoded) throws Exception {
        AccessibilityNodeInfo field;
        boolean focus;
        Bundle arguments = new Bundle();
        try {
            String text = "";
            if (!encoded.equals("-")) {
                text = new String(Base64.decode(encoded, Base64.DEFAULT), StandardCharsets.UTF_8);
            }
            arguments.putCharSequence(
                    AccessibilityNodeInfo.ACTION_ARGUMENT_SET_TEXT_CHARSEQUENCE, text);
            usableForInput();
            // Before the wait, so that a change of touch mode is over when the screen is read.
            boolean canRestore = touchModeOn();
            idle();
            usableForInput();
            AccessibilityNodeInfo root = root();
            sameDialog(root);
            field = editableAt(root, x, y, 0);
            focus = canRestore && field != null && !field.isFocused() && field.isFocusable() && !focusesAnotherFirst(root, field);
        } catch (Unsent error) {
            throw error;
        } catch (Exception error) {
            throw new Unsent("the field could not be read");
        }
        if (field == null || !field.isEnabled()) {
            throw new Unsent("that ref is not one editable field");
        }
        if (!focus) {
            setText(field, arguments);
            return;
        }
        typing.lock();
        try {
            touchModeOwed = true;
            appAnswered = false;
            focus(field);
            setText(field, arguments);
        } finally {
            if (touchModeOn() && appAnswered) {
                touchModeOwed = false;
            }
            typing.unlock();
        }
    }

    private static void setText(AccessibilityNodeInfo field, Bundle arguments) {
        if (!field.performAction(AccessibilityNodeInfo.ACTION_SET_TEXT, arguments)) {
            throw new IllegalStateException("the field did not confirm the new text");
        }
    }

    /**
     * Whether asking for the focus would give it to another text field for a moment. ACTION_FOCUS ends touch
     * mode, and if nothing has the focus then, Android first gives it to the first control that takes it. A
     * form can answer the blur that follows with an error about a field that nobody touched.
     */
    private static boolean focusesAnotherFirst(AccessibilityNodeInfo root, AccessibilityNodeInfo field) {
        if (root.findFocus(AccessibilityNodeInfo.FOCUS_INPUT) != null) {
            return false;
        }
        AccessibilityNodeInfo first = firstFocusable(root, 0);
        return first != null && first.isEditable() && !first.equals(field);
    }

    /**
     * The first control in the tree that takes the focus and has none inside it that does. One that is
     * scrolled out of sight counts, because Android gives it the focus too.
     */
    private static AccessibilityNodeInfo firstFocusable(AccessibilityNodeInfo node, int depth) {
        int count = depth < MAX_DEPTH ? node.getChildCount() : 0;
        for (int i = 0; i < count; i++) {
            AccessibilityNodeInfo child = node.getChild(i);
            AccessibilityNodeInfo found = child == null ? null : firstFocusable(child, depth + 1);
            if (found != null) {
                return found;
            }
        }
        return node.isFocusable() && node.isEnabled() ? node : null;
    }

    /**
     * Puts the device in touch mode, its normal state, which ACTION_FOCUS ends. Out of it, the next screen that
     * opens gives its first field the focus by itself. False if this Android doesn't let the helper do that.
     */
    private static boolean touchModeOn() {
        try {
            // Without the permission the call below does nothing and doesn't say so.
            Object binder =
                    Class.forName("android.os.ServiceManager")
                            .getMethod("getService", String.class)
                            .invoke(null, "activity");
            Object activities =
                    Class.forName("android.app.IActivityManager$Stub")
                            .getMethod("asInterface", android.os.IBinder.class)
                            .invoke(null, binder);
            Object permission =
                    Class.forName("android.app.IActivityManager")
                            .getMethod("checkPermission", String.class, int.class, int.class)
                            .invoke(activities, TOUCH_MODE_PERMISSION, Process.myPid(), Process.myUid());
            if (!permission.equals(PackageManager.PERMISSION_GRANTED)) {
                return false;
            }
            new Instrumentation().setInTouchMode(true);
            return true;
        } catch (ReflectiveOperationException | RuntimeException | LinkageError error) {
            return false;
        }
    }

    /**
     * Gives a field the input focus, as a tap on it would, so the app shows what it shows on focus. A field
     * that refuses is left as it is. The app can move, change or replace the field meanwhile, so this
     * returns only if the node still stands for the field that was picked.
     */
    private void focus(AccessibilityNodeInfo field) throws Untyped {
        String identity = fieldIdentity(field);
        String text = String.valueOf(field.getText());
        Rect place = new Rect();
        field.getBoundsInScreen(place);
        long asked = SystemClock.uptimeMillis();
        boolean accepted = field.performAction(AccessibilityNodeInfo.ACTION_FOCUS);
        if (!accepted && SystemClock.uptimeMillis() - asked >= FROZEN_MS) {
            throw new Untyped("the app stopped answering");
        }
        boolean there;
        try {
            clearCache();
            there = field.refresh();
        } catch (Exception error) {
            throw new Untyped("the field could not be read again");
        }
        if (!there) {
            // The app may be frozen, with the focus still to come, so touch mode stays owed.
            throw new Untyped("the field went away or was replaced");
        }
        appAnswered = true;
        Rect now = new Rect();
        field.getBoundsInScreen(now);
        // A field may change its text or move. When it did both, it can be another row's by now.
        boolean another = !now.equals(place) && !text.equals(String.valueOf(field.getText()));
        if (another || !field.isEnabled() || !field.isEditable() || !identity.equals(fieldIdentity(field))) {
            throw new Untyped("the field turned into another one");
        }
    }

    /** What stays the same about a field while it moves or its text changes. */
    private static String fieldIdentity(AccessibilityNodeInfo field) {
        return field.getWindowId()
                + "\n" + field.getPackageName()
                + "\n" + field.getClassName()
                + "\n" + field.getViewIdResourceName()
                + "\n" + field.getContentDescription()
                + "\n" + field.getHintText()
                + "\n" + field.isPassword();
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
