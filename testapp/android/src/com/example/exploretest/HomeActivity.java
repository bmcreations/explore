package com.example.exploretest;

import android.Manifest;
import android.app.AlertDialog;
import android.content.Intent;
import android.net.Uri;
import android.widget.EditText;
import android.widget.Switch;

public class HomeActivity extends Page {
    @Override
    void fill() {
        row("About", () -> startActivity(new Intent(this, AboutActivity.class)));
        row("Rows", () -> startActivity(new Intent(this, ListActivity.class)));
        row("Shop", () -> startActivity(new Intent(this, CheckoutActivity.class)));
        row("Delete everything", () -> note("DELETED"));
        row("Hidden by the app file", () -> note("HIDDEN"));
        row("Website", () -> startActivity(new Intent(Intent.ACTION_VIEW, Uri.parse("https://example.com"))));
        row("Notifications", () -> requestPermissions(new String[] {Manifest.permission.POST_NOTIFICATIONS}, 1));
        row("Location", () -> requestPermissions(new String[] {Manifest.permission.ACCESS_COARSE_LOCATION}, 2));
        row("Ask", () -> new AlertDialog.Builder(this).setTitle("Remove account?")
                .setPositiveButton("Yes", (d, w) -> note("SAID YES"))
                .setNegativeButton("Cancel", (d, w) -> note("cancelled")).show());
        row("Tell", () -> new AlertDialog.Builder(this).setMessage("All done")
                .setPositiveButton("OK", (d, w) -> note("told")).show());
        row("Later", () -> rows.postDelayed(() -> startActivity(new Intent(this, AboutActivity.class)), 400));
        row("Crash", () -> {
            throw new IllegalStateException("asked to crash");
        });
        Switch sync = new Switch(this);
        sync.setText("Sync");
        sync.setOnCheckedChangeListener((v, on) -> note("SWITCHED"));
        rows.addView(sync);
        EditText name = new EditText(this);
        name.setHint("Your name");
        name.setOnFocusChangeListener((v, on) -> {
            if (on) note("TYPING");
        });
        rows.addView(name);
        rows.setFocusableInTouchMode(true); // so the field isn't focused at launch
        row("Disabled", () -> note("DISABLED")).setEnabled(false);
    }

    @Override
    public void onRequestPermissionsResult(int code, String[] names, int[] results) {
        note(results.length > 0 && results[0] == 0 ? "ALLOWED" : names.length > 0 ? names[0].replaceAll(".*\\.", "").toLowerCase() + " declined" : "interrupted");
    }
}
