package com.example;

import java.util.List;

public class Example {
    private int count;

    public Example(int count) {
        this.count = count;
    }

    public int getCount() {
        return count;
    }

    static <T> List<T> wrap(T item) {
        if (item == null) {
            return List.of();
        }
        return List.of(item);
    }

    interface Listener {
        void onEvent(String name);
    }

    enum Mode { ON, OFF }
}
