package dev.niduslabs.focusform;

import android.app.Activity;
import android.os.Bundle;
import android.view.View;
import android.widget.EditText;
import android.widget.LinearLayout;
import android.widget.TextView;

/** Two fields, a text that says which one has the focus, and one that says when First was left empty. */
public final class Form extends Activity implements View.OnFocusChangeListener {
    private LinearLayout stack;
    private TextView focus;
    private TextView problem;

    @Override
    protected void onCreate(Bundle state) {
        super.onCreate(state);
        stack = new LinearLayout(this);
        stack.setOrientation(LinearLayout.VERTICAL);
        stack.setPadding(50, 250, 50, 50);
        setContentView(stack);
        focus = text("Focus: none");
        problem = text("No problem");
        field("First");
        field("Second");
    }

    @Override
    public void onFocusChange(View view, boolean gained) {
        String name = String.valueOf(((EditText) view).getHint());
        focus.setText("Focus: " + (gained ? name : "none"));
        if (!gained && name.equals("First") && ((EditText) view).length() == 0) {
            problem.setText("First is required");
        }
    }

    private TextView text(String text) {
        TextView view = new TextView(this);
        view.setText(text);
        stack.addView(view);
        return view;
    }

    private void field(String name) {
        EditText field = new EditText(this);
        field.setHint(name);
        field.setSingleLine();
        field.setOnFocusChangeListener(this);
        stack.addView(field);
    }
}
