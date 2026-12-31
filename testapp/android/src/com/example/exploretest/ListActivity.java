package com.example.exploretest;

public class ListActivity extends Page {
    @Override
    void fill() {
        for (int i = 1; i <= 30; i++) row("Row " + i, () -> {});
    }
}
