package main

import "testing"

func TestWindowBackgroundFollowsAppearance(t *testing.T) {
	for _, s := range []string{"Dark\n", "dark", " Dark "} {
		if !isDarkStyle(s) {
			t.Errorf("isDarkStyle(%q) = false", s)
		}
	}
	for _, s := range []string{"", "Light", "\n"} {
		if isDarkStyle(s) {
			t.Errorf("isDarkStyle(%q) = true", s)
		}
	}
	if c := windowBackground(true); *c != windowDark || c.A != 255 {
		t.Errorf("dark: %+v", c)
	}
	if c := windowBackground(false); *c != windowLight || c.A != 255 {
		t.Errorf("light: %+v", c)
	}
	// 返した色を書き換えても、次の呼び出しには響かない
	windowBackground(true).R = 99
	if windowBackground(true).R != windowDark.R {
		t.Error("windowDark が書き換わった")
	}
}
