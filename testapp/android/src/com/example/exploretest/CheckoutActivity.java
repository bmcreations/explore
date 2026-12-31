package com.example.exploretest;

public class CheckoutActivity extends Page { // blocked by the app file
    @Override
    void fill() {
        row("Continue", () -> note("CHECKED OUT"));
    }
}
