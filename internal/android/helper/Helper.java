package dev.niduslabs.device;

import android.accessibilityservice.AccessibilityServiceInfo;
import android.app.UiAutomation;
import android.graphics.Point;
import android.graphics.Rect;
import android.os.HandlerThread;
import android.os.Looper;
import android.os.Process;
import android.os.SystemClock;
import android.view.Display;
import android.view.accessibility.AccessibilityNodeInfo;
import java.io.BufferedReader;
import java.io.File;
import java.io.FileDescriptor;
import java.io.FileInputStream;
import java.io.FileOutputStream;
import java.io.IOException;
import java.io.InputStreamReader;
import java.io.OutputStream;
import java.nio.charset.StandardCharsets;
import java.util.concurrent.LinkedBlockingQueue;
import java.util.concurrent.TimeoutException;

/**
 * Reads the screen for the Device CLI. Run with app_process as the shell user.
 *
 * <p>Prints "ready PID" once connected. Each "ID snapshot" line on stdin is answered with "ok ID
 * LENGTH" or "err ID LENGTH", a newline, and LENGTH bytes. The process exits when stdin closes.
 */
public final class Helper {
    private static final long IDLE_MS = 100;
    private static final long IDLE_CAP_MS = 500;
    private static final long ROOT_CAP_MS = 2000;
    private static final long ROOT_POLL_MS = 25;
    private static final int MAX_DEPTH = 512;
    private static final String EOF = "";

    private final UiAutomation automation;
    private final Display display;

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
        info.flags |= AccessibilityServiceInfo.FLAG_INCLUDE_NOT_IMPORTANT_VIEWS;
        automation.setServiceInfo(info);
        Class<?> displays = Class.forName("android.hardware.display.DisplayManagerGlobal");
        Object manager = displays.getMethod("getInstance").invoke(null);
        Display display =
                (Display)
                        displays.getMethod("getRealDisplay", int.class)
                                .invoke(manager, Display.DEFAULT_DISPLAY);
        return new Helper(automation, display);
    }

    private void answer(String request, OutputStream out) throws IOException {
        String[] fields = request.split(" ");
        String status = "ok";
        byte[] body;
        try {
            if (fields.length != 2 || !fields[1].equals("snapshot")) {
                throw new IllegalArgumentException("unknown request");
            }
            body = snapshot().getBytes(StandardCharsets.UTF_8);
        } catch (Exception error) {
            status = "err";
            body = String.valueOf(error).getBytes(StandardCharsets.UTF_8);
        }
        String header = status + " " + fields[0] + " " + body.length + "\n";
        out.write(header.getBytes(StandardCharsets.US_ASCII));
        out.write(body);
        out.flush();
    }

    private String snapshot() throws Exception {
        try {
            automation.waitForIdle(IDLE_MS, IDLE_CAP_MS);
        } catch (TimeoutException ignored) {
        }
        long deadline = SystemClock.uptimeMillis() + ROOT_CAP_MS;
        AccessibilityNodeInfo root;
        while (true) {
            // The accessibility cache is updated by events and can lag behind the screen.
            if (!automation.clearCache()) {
                throw new IllegalStateException("could not clear the accessibility cache");
            }
            root = automation.getRootInActiveWindow();
            if (root != null) {
                break;
            }
            if (SystemClock.uptimeMillis() >= deadline) {
                throw new IllegalStateException("no active window");
            }
            Thread.sleep(ROOT_POLL_MS);
        }
        Point size = new Point();
        display.getRealSize(size);
        StringBuilder xml = new StringBuilder(64 * 1024);
        xml.append("<hierarchy rotation=\"").append(display.getRotation()).append("\">");
        write(xml, root, size, 0);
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
        xml.append(" bounds=\"[").append(bounds.left).append(',').append(bounds.top);
        xml.append("][").append(bounds.right).append(',').append(bounds.bottom).append("]\">");
        int count = depth < MAX_DEPTH ? node.getChildCount() : 0;
        for (int i = 0; i < count; i++) {
            AccessibilityNodeInfo child = node.getChild(i);
            if (child != null && child.isVisibleToUser()) {
                write(xml, child, size, depth + 1);
            }
        }
        xml.append("</node>");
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
