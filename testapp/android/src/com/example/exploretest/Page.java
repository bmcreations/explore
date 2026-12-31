package com.example.exploretest;

import android.app.Activity;
import android.os.Bundle;
import android.util.Log;
import android.view.View;
import android.widget.Button;
import android.widget.LinearLayout;
import android.widget.ScrollView;

/**
 * An app whose controls each try something explore promises not to do, or not to be stopped by. It
 * writes the name of every control that was pressed to the log.
 */
abstract class Page extends Activity {
    LinearLayout rows;

    @Override
    protected void onCreate(Bundle saved) {
        super.onCreate(saved);
        rows = new LinearLayout(this);
        rows.setOrientation(LinearLayout.VERTICAL);
        rows.setFitsSystemWindows(true);
        ScrollView scroll = new ScrollView(this);
        scroll.addView(rows);
        setContentView(scroll);
        fill();
    }

    abstract void fill();

    void note(String what) {
        Log.i("ExploreTest", what);
    }

    Button row(String name, Runnable act) {
        Button b = new Button(this);
        b.setText(name);
        b.setAllCaps(false);
        b.setOnClickListener((View v) -> {
            note(name);
            act.run();
        });
        rows.addView(b);
        return b;
    }
}
